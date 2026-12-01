package hasavshevet

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"
)

// A Masofon import refused for a reason that passes (retry: another station
// issuing holds the "Inv" semaphore, a second run of the BAT, a reduce, a
// deadlock) imports nothing and leaves IMOVEIN.doc for "the next run".
// Hashavshevet has no queue: every company's BAT is its own has.exe, and on
// a busy install the refusal is common (digi-brain
// reverse-engineering/hashavshevet/concurrency.md). The connector runs its
// BAT only when it sends an order, so before this the next order overwrote
// the waiting IMOVEIN.doc and the refused order never reached Hashavshevet.
//
// Now:
//   - a retry is run again in place, after importRetryWaits, while the file
//     is still there; the worker holds the order meanwhile, so later orders
//     wait (the queue Hashavshevet lacks);
//   - before a new order's files are written, a file the previous order left
//     after a retry is run again; when it still is not taken, the new order
//     is refused retryable (nothing written) instead of overwriting it.
// Only a retry is held back: a refused, duplicate, not_run or unknown file
// is overwritten as before (it would never import, or nothing says why).

// importRetryWaits are the pauses before each extra run of a refused-but-
// passing import: three more runs, about 50 s in all.
var importRetryWaits = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

// ErrImportWaiting refuses a new order while the previous order's IMOVEIN.doc
// still waits for an import that was refused for a passing reason: writing
// would overwrite it. The order is retryable (nothing is written).
var ErrImportWaiting = errors.New("the previous order's IMOVEIN.doc is still waiting for Hashavshevet's import")

// waitingImport is the order whose IMOVEIN.doc a retry left in sendOrderDir.
type waitingImport struct {
	order    int64
	asmahta2 string
	docBytes []byte
}

// wait pauses before an extra run; ctx ends it early. A test seam replaces it.
func (s *Sender) wait(ctx context.Context, d time.Duration) error {
	if s.retryWait != nil {
		return s.retryWait(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// retryWhileTransient runs the importer again for the order's file while the
// check says retry and the file is still in sendOrderDir.
func (s *Sender) retryWhileTransient(ctx context.Context, check *ImportCheck, dir, bat, hasExe string, orderNum int64, asmahta2 string) *ImportCheck {
	ourFile := filepath.Join(dir, "IMOVEIN.doc")
	attempts := 1
	for _, d := range importRetryWaits {
		if check.Outcome != OrderOutcomeRetry {
			break
		}
		if _, err := os.Stat(ourFile); err != nil {
			s.log.Warn(fmt.Sprintf("import retry orderNumber=%d: IMOVEIN.doc is gone (another run took it); not run again — confirm the order in Hashavshevet", orderNum))
			break
		}
		s.log.Warn(fmt.Sprintf("import retry orderNumber=%d: refused for a passing reason (%s); running the importer again in %s", orderNum, retryReason(check), d))
		if err := s.wait(ctx, d); err != nil {
			break
		}
		attempts++
		check = s.runImport(ctx, dir, bat, hasExe, orderNum, asmahta2)
	}
	if attempts > 1 {
		check.Attempts = attempts
	}
	return check
}

// retryReason is the check's own words for the refusal, for the log.
func retryReason(c *ImportCheck) string {
	if c.RunLog != nil {
		if len(c.RunLog.Errors) > 0 {
			return c.RunLog.Errors[0]
		}
		if len(c.RunLog.SystemErrors) > 0 {
			return c.RunLog.SystemErrors[0]
		}
	}
	return c.Detail
}

// settleWaitingImport runs the importer again for the file a previous retry
// left, before the next order's files are written. nil: nothing waits, or
// the file was taken. ErrImportWaiting: it still waits.
func (s *Sender) settleWaitingImport(ctx context.Context, dir, bat, hasExe string) error {
	w := s.waiting
	if w == nil {
		return nil
	}
	ourFile := filepath.Join(dir, "IMOVEIN.doc")
	cur, err := os.ReadFile(ourFile)
	if err != nil || !bytes.Equal(cur, w.docBytes) {
		// Gone (imported, or moved by a person), or another file now: nothing of ours waits.
		s.waiting = nil
		return nil
	}
	check := s.runImport(ctx, dir, bat, hasExe, w.order, w.asmahta2)
	check = s.retryWhileTransient(ctx, check, dir, bat, hasExe, w.order, w.asmahta2)
	s.log.Info(fmt.Sprintf("import check orderNumber=%d (run again before the next order) outcome=%s result=%s", w.order, check.Outcome, check.Result))
	if cur, err := os.ReadFile(ourFile); err == nil && bytes.Equal(cur, w.docBytes) && check.Outcome == OrderOutcomeRetry {
		return fmt.Errorf("%w: order %d (%s)", ErrImportWaiting, w.order, retryReason(check))
	}
	s.waiting = nil
	return nil
}

// noteWaiting remembers the order whose file a retry left, so the next order
// runs it again first instead of overwriting it.
func (s *Sender) noteWaiting(check *ImportCheck, dir string, orderNum int64, asmahta2 string, docBytes []byte) {
	s.waiting = nil
	if check == nil || check.Outcome != OrderOutcomeRetry {
		return
	}
	if cur, err := os.ReadFile(filepath.Join(dir, "IMOVEIN.doc")); err == nil && bytes.Equal(cur, docBytes) {
		s.waiting = &waitingImport{order: orderNum, asmahta2: asmahta2, docBytes: docBytes}
		s.log.Warn(fmt.Sprintf("import retry orderNumber=%d: still refused after %d runs; IMOVEIN.doc stays and is run again before the next order", orderNum, max(check.Attempts, 1)))
	}
}

// historyOrderOf names the order whose history copy has the bytes of b, the
// newest first among at most 50: for a log line about a file found waiting.
func historyOrderOf(dir string, b []byte) int64 {
	entries, err := os.ReadDir(filepath.Join(dir, "history"))
	if err != nil {
		return 0
	}
	var nums []int64
	for _, e := range entries {
		if n, err := strconv.ParseInt(e.Name(), 10, 64); err == nil && e.IsDir() {
			nums = append(nums, n)
		}
	}
	sort.Slice(nums, func(i, j int) bool { return nums[i] > nums[j] })
	for i, n := range nums {
		if i == 50 {
			break
		}
		h, err := os.ReadFile(filepath.Join(dir, "history", strconv.FormatInt(n, 10), fmt.Sprintf("IMOVEIN_%d.doc", n)))
		if err == nil && bytes.Equal(h, b) {
			return n
		}
	}
	return 0
}
