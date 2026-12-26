package digiviews

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type logLines []string

func (l *logLines) Info(m string) { *l = append(*l, "info "+m) }
func (l *logLines) Warn(m string) { *l = append(*l, "warn "+m) }

func TestTheNightlyCheckIsRecorded(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	d, _, own := applied(t)
	dir := t.TempDir()
	var log logLines

	// A box that applied nothing checks nothing.
	if !checkOnce(ctx, dir, own, sample, &log) || len(log) != 0 {
		t.Fatalf("without a record: %q", log)
	}
	if rec, err := ReadRecord(dir); err != nil || rec != nil {
		t.Fatalf("without a record: %+v, %v", rec, err)
	}

	if err := SaveApplied(dir, Applied{Version: sample.Version, At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if !checkOnce(ctx, dir, own, sample, &log) {
		t.Fatal("a whole installation was not checked")
	}
	rec, err := ReadRecord(dir)
	if err != nil || rec == nil || rec.Check == nil || !rec.Check.OK || rec.Applied.Version != "1.0.0" {
		t.Fatalf("whole: %+v, %v", rec, err)
	}

	run(t, d.DB, "ALTER VIEW digi.items AS SELECT ItemKey, Price FROM dbo.Items")
	if !checkOnce(ctx, dir, own, sample, &log) {
		t.Fatal("a changed view is a finding, not a check to repeat")
	}
	if rec, err = ReadRecord(dir); err != nil || rec.Check.OK || len(rec.Check.Findings) != 1 {
		t.Fatalf("changed: %+v, %v", rec.Check, err)
	}
	if last := log[len(log)-1]; !strings.HasPrefix(last, "warn ") || !strings.Contains(last, "items") {
		t.Errorf("the log says %q", last)
	}

	// A service that stops during a check leaves the last one as it was.
	stopped, cancel := context.WithCancel(ctx)
	cancel()
	checkOnce(stopped, dir, own, sample, &log)
	if after, err := ReadRecord(dir); err != nil || !after.Check.At.Equal(rec.Check.At) {
		t.Errorf("a stopped check was recorded: %+v, %v", after, err)
	}

	// A database that does not answer is no finding, and is tried again soon.
	_ = own.Close()
	if checkOnce(ctx, dir, own, sample, &log) {
		t.Error("a check that could not be made passes for one")
	}
	if rec, err = ReadRecord(dir); err != nil || rec.Check.OK || rec.Check.Error == "" {
		t.Errorf("unanswered: %+v, %v", rec.Check, err)
	}

	// A new apply starts without a check; remove forgets both.
	if err := SaveApplied(dir, Applied{Version: "1.1.0"}); err != nil {
		t.Fatal(err)
	}
	if rec, err = ReadRecord(dir); err != nil || rec.Check != nil {
		t.Errorf("after a new apply: %+v, %v", rec, err)
	}
	if err := Forget(dir); err != nil {
		t.Fatal(err)
	}
	if files, _ := os.ReadDir(dir); len(files) != 0 {
		t.Errorf("remove left %v", files)
	}
}

func TestADamagedRecordIsAnError(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, appliedFile), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if rec, err := ReadRecord(dir); err == nil || rec != nil {
		t.Errorf("%+v, %v", rec, err)
	}
}

func TestNextNight(t *testing.T) {
	at := func(d, h, m int) time.Time { return time.Date(2026, 12, d, h, m, 0, 0, time.Local) }
	for _, c := range []struct{ now, want time.Time }{
		{at(26, 2, 59), at(26, 3, 0)}, {at(26, 3, 0), at(27, 3, 0)}, {at(31, 12, 0), at(32, 3, 0)},
	} {
		if got := nextNight(c.now); !got.Equal(c.want) {
			t.Errorf("after %v: %v, want %v", c.now, got, c.want)
		}
	}
}
