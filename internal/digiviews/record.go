package digiviews

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/digitrade-e/digi-erp-connector/internal/platform/atomicfile"
)

// The box remembers, in its data directory, that views were applied and what the last check of them said. What reads
// through the views asks the last check: none, an old one or a failed one means the views are not to be used.

const (
	appliedFile = "digi-views-applied.json"
	checkFile   = "digi-views-check.json"
)

// Applied is the last apply on this box.
type Applied struct {
	Version string    `json:"version"`
	At      time.Time `json:"at"`
}

// Report is one check of the views (Verify), whoever ran it.
type Report struct {
	At time.Time `json:"at"`
	// Version is the one the checking connector ships.
	Version  string   `json:"version"`
	OK       bool     `json:"ok"`
	Findings []string `json:"findings,omitempty"`
	// Error: the check could not be made (the database did not answer).
	Error string `json:"error,omitempty"`
}

// Record is both; Check is nil when none was made since the apply.
type Record struct {
	Applied Applied `json:"applied"`
	Check   *Report `json:"check"`
}

// SaveApplied records an apply. The checks before it no longer count.
func SaveApplied(dir string, a Applied) error {
	if err := remove(filepath.Join(dir, checkFile)); err != nil {
		return err
	}
	return save(filepath.Join(dir, appliedFile), a)
}

// Forget removes the record: the views were removed.
func Forget(dir string) error {
	return errors.Join(remove(filepath.Join(dir, appliedFile)), remove(filepath.Join(dir, checkFile)))
}

// ReadRecord is this box's record; nil when no views were applied from it.
func ReadRecord(dir string) (*Record, error) {
	var r Record
	if ok, err := load(filepath.Join(dir, appliedFile), &r.Applied); err != nil || !ok {
		return nil, err
	}
	var c Report
	ok, err := load(filepath.Join(dir, checkFile), &c)
	if ok {
		r.Check = &c
	}
	return &r, err
}

// checkTime bounds one check: a few dozen reads of the catalogue.
const checkTime = 2 * time.Minute

// Look runs Verify and says what it found, recording nothing.
func Look(ctx context.Context, db *sql.DB, c Catalog, now time.Time) Report {
	ctx, cancel := context.WithTimeout(ctx, checkTime)
	defer cancel()
	findings, err := Verify(ctx, db, c)
	r := Report{At: now.UTC(), Version: c.Version, OK: err == nil && len(findings) == 0, Findings: findings}
	if err != nil {
		r.Error = printable(err.Error())
	}
	return r
}

// CheckAndSave is Look, recorded. The error is of the record, not of the check.
func CheckAndSave(ctx context.Context, dir string, db *sql.DB, c Catalog, now time.Time) (Report, error) {
	r := Look(ctx, db, c, now)
	if ctx.Err() != nil {
		return r, ctx.Err() // the service stops: this says nothing about the views
	}
	return r, save(filepath.Join(dir, checkFile), r)
}

// Log is what Nightly writes to.
type Log interface {
	Info(msg string)
	Warn(msg string)
}

const (
	nightlyHour = 3 // local time
	retryAfter  = 15 * time.Minute
)

// Nightly checks the views at the start and every night, on a box that applied them, until ctx ends. An upgrade of the
// ERP, a restored database or a changed grant shows in state by the next morning.
func Nightly(ctx context.Context, dir string, db *sql.DB, c Catalog, log Log) {
	for {
		wait := time.Until(nextNight(time.Now()))
		if !checkOnce(ctx, dir, db, c, log) {
			wait = min(wait, retryAfter)
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// checkOnce is false when a check was due and could not be made.
func checkOnce(ctx context.Context, dir string, db *sql.DB, c Catalog, log Log) bool {
	rec, err := ReadRecord(dir)
	if err != nil {
		log.Warn("DIGI VIEWS: the record cannot be read: " + err.Error())
		return false
	}
	if rec == nil {
		return true
	}
	r, err := CheckAndSave(ctx, dir, db, c, time.Now())
	switch {
	case ctx.Err() != nil:
	case err != nil:
		log.Warn("DIGI VIEWS: the check could not be recorded: " + err.Error())
		return false
	case r.OK:
		log.Info("DIGI VIEWS: version " + r.Version + " is as shipped")
	case r.Error != "":
		log.Warn("DIGI VIEWS: the check could not be made: " + r.Error)
		return false
	default:
		log.Warn(fmt.Sprintf("DIGI VIEWS: not to be used, %d finding(s): %q", len(r.Findings), r.Findings))
	}
	return true
}

func nextNight(now time.Time) time.Time {
	next := time.Date(now.Year(), now.Month(), now.Day(), nightlyHour, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = time.Date(now.Year(), now.Month(), now.Day()+1, nightlyHour, 0, 0, 0, now.Location())
	}
	return next
}

func save(path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return atomicfile.Write(path, append(b, '\n'), 0o600)
}

func load(path string, v any) (bool, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return false, fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return true, nil
}

func remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
