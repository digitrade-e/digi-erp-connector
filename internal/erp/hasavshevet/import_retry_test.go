package hasavshevet

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const semaphoreRefusal = "[19/11/26 11:00:01] ERROR תחנה אחרת מעדכנת קובץ הגדרות או מפיקה\n"

// retrySender is a model (b) sender whose importer answers runs[i] on its
// i-th run: "busy" (another station issuing: a retry), "imported" (the file
// taken: renamed as Masofon does), "refused" (a real refusal). Past the list
// the last answer repeats. It returns the sender, sendOrderDir and the run
// count.
func retrySender(t *testing.T, runs ...string) (*Sender, string, *int) {
	t.Helper()
	n := 0
	var logs string
	s, dir, l := batSenderWithINI(t, false, func(_ context.Context, _ string, _ *Sender, dir string) (int, string, error) {
		kind := runs[min(n, len(runs)-1)]
		n++
		f := filepath.Join(dir, "imovein.doc")
		switch kind {
		case "busy":
			writeRunLog(t, logs, "digi.bat", "err", time.Now(), runBlock("digi.bat", "company_db -6 -"+f, semaphoreRefusal))
		case "refused":
			writeRunLog(t, logs, "digi.bat", "err", time.Now(), runBlock("digi.bat", "company_db -6 -"+f, refusedSection(f, itemRefusal)))
		case "imported":
			writeRunLog(t, logs, "digi.bat", "ok", time.Now(), runBlock("digi.bat", "company_db -6 -"+f, importedSection(f)))
			if err := os.Rename(filepath.Join(dir, "IMOVEIN.doc"), filepath.Join(dir, "IMOVEIN.doc.x.MASOFON2.BAK")); err != nil {
				t.Errorf("rename: %v", err)
			}
		}
		return 0, "", nil
	})
	logs = l
	return s, dir, &n
}

// Refused for a passing reason, then taken: run again in place, imported on
// the second run, nothing left waiting.
func TestImportRetry_RunAgainUntilTaken(t *testing.T) {
	s, dir, runs := retrySender(t, "busy", "imported")
	var waited []time.Duration
	s.retryWait = func(_ context.Context, d time.Duration) error { waited = append(waited, d); return nil }
	res, err := s.processOrderWithNumber(context.Background(), drainTestOrder(1), 42)
	if err != nil {
		t.Fatal(err)
	}
	c := res.Import
	if c == nil || c.Outcome != OrderOutcomeImported || c.Attempts != 2 || *runs != 2 {
		t.Fatalf("import check = %+v after %d runs; want imported on the second run", c, *runs)
	}
	if len(waited) != 1 || waited[0] != importRetryWaits[0] {
		t.Errorf("waited %v; want one pause of %v", waited, importRetryWaits[0])
	}
	if s.waiting != nil {
		t.Errorf("an imported order is left waiting: %+v", s.waiting)
	}
	if _, err := os.Stat(filepath.Join(dir, "IMOVEIN.doc")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("IMOVEIN.doc is still there: %v", err)
	}
}

// Still refused after every run: the file stays and is remembered; the next
// order runs it again first and, while it still waits, is refused retryable
// with nothing written — the waiting order is never overwritten.
func TestImportRetry_NextOrderNeverOverwritesAWaitingFile(t *testing.T) {
	s, dir, runs := retrySender(t, "busy")
	res, err := s.processOrderWithNumber(context.Background(), drainTestOrder(1), 42)
	if err != nil {
		t.Fatal(err)
	}
	want := len(importRetryWaits) + 1
	if c := res.Import; c == nil || c.Outcome != OrderOutcomeRetry || c.Attempts != want || *runs != want {
		t.Fatalf("import check = %+v after %d runs; want retry after %d runs", c, *runs, want)
	}
	first, _ := os.ReadFile(filepath.Join(dir, "IMOVEIN.doc"))
	if s.waiting == nil || s.waiting.order != 42 {
		t.Fatalf("order 42 is not remembered as waiting: %+v", s.waiting)
	}

	_, err = s.processOrderWithNumber(context.Background(), drainTestOrder(2), 43)
	if !errors.Is(err, ErrImportWaiting) || !errors.Is(err, ErrOrderNotWritten) {
		t.Fatalf("order 43: %v; want ErrImportWaiting, retryable (not written)", err)
	}
	if now, _ := os.ReadFile(filepath.Join(dir, "IMOVEIN.doc")); !bytes.Equal(now, first) {
		t.Fatal("order 43 overwrote order 42's waiting IMOVEIN.doc")
	}
	if _, err := os.Stat(filepath.Join(dir, "history", "43")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("order 43 left a history folder: %v", err)
	}
	if *runs != 2*want {
		t.Errorf("%d runs; want order 42's file run again %d times before order 43", *runs, want)
	}
}

// The waiting file is taken when it is run again before the next order: the
// next order is written as usual.
func TestImportRetry_WaitingFileTakenThenNextOrderWritten(t *testing.T) {
	s, dir, _ := retrySender(t, "busy", "busy", "busy", "busy", "imported")
	if _, err := s.processOrderWithNumber(context.Background(), drainTestOrder(1), 42); err != nil {
		t.Fatal(err)
	}
	if s.waiting == nil {
		t.Fatal("order 42 is not waiting")
	}
	res, err := s.processOrderWithNumber(context.Background(), drainTestOrder(2), 43)
	if err != nil {
		t.Fatalf("order 43: %v", err)
	}
	if res.Import == nil || res.Import.Outcome != OrderOutcomeImported || s.waiting != nil {
		t.Fatalf("order 43: %+v, waiting %+v", res.Import, s.waiting)
	}
	if _, err := os.Stat(filepath.Join(dir, "history", "43", "IMOVEIN_43.doc")); err != nil {
		t.Errorf("order 43 was not written: %v", err)
	}
}

// A real refusal is not run again and does not hold the next order (it would
// never import: today's behaviour, hasMoveRefusedOrders moves it aside).
func TestImportRetry_ARealRefusalIsNotRunAgain(t *testing.T) {
	s, _, runs := retrySender(t, "refused")
	res, err := s.processOrderWithNumber(context.Background(), drainTestOrder(1), 42)
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Import; c == nil || c.Outcome != OrderOutcomeRefused || c.Attempts != 0 || *runs != 1 || s.waiting != nil {
		t.Fatalf("import check = %+v after %d runs, waiting %+v; want refused after one run, nothing waiting", c, *runs, s.waiting)
	}
	if _, err := s.processOrderWithNumber(context.Background(), drainTestOrder(2), 43); err != nil {
		t.Fatalf("order 43 after a refusal: %v", err)
	}
}

// A context ending during a pause stops the retries: the order keeps its retry.
func TestImportRetry_StopsWhenTheContextEnds(t *testing.T) {
	s, _, runs := retrySender(t, "busy")
	s.retryWait = func(context.Context, time.Duration) error { return context.Canceled }
	res, err := s.processOrderWithNumber(context.Background(), drainTestOrder(1), 42)
	if err != nil {
		t.Fatal(err)
	}
	if c := res.Import; c == nil || c.Outcome != OrderOutcomeRetry || *runs != 1 || c.Attempts != 0 {
		t.Fatalf("import check = %+v after %d runs; want retry after one run", c, *runs)
	}
}
