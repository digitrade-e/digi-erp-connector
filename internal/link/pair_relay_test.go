package link

import (
	"strings"
	"testing"
	"time"
)

// Plan 103: a pairing token names the relay its code was made at. pair writes that relay and the code in one save, so
// the link redeems the code there and shows it to no other relay — the default, the Hub's, least of all.
func TestAPairingTokenIsRedeemedAtItsRelayOnly(t *testing.T) {
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	vm.mu.Lock()
	vm.codes["ABCDEFGHJK"] = "groopy-new"
	vm.mu.Unlock()

	m := testMachine(t) // the Machine and the link's Store share its data directory and its secrets
	if _, err := m.Pair("abcde-fghjk@" + strings.ToUpper(vmName)); err != nil {
		t.Fatal(err)
	}
	keys, err := m.Keys()
	if err != nil {
		t.Fatal(err)
	}
	_, kr := team(t, 1)
	b := startBoxOn(t, m.Store(), keys, kr, "127.0.0.1:1", n.tune(nil))

	var st State
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if st, _ = b.store.LoadState(); st.Box == "groopy-new" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the code was not redeemed at the token's relay within 5 s: link.yaml %+v", st)
		}
	}
	if st.PairCode != "" || st.Relay != "wss://"+vmName+"/link" {
		t.Fatalf("link.yaml after the code was redeemed: %+v", st)
	}
	if got := hub.reqs.Load(); got != 0 {
		t.Fatalf("the Hub's relay got %d requests: the code was shown to a relay it was not made at", got)
	}
	if vm.hellos.Load() < 1 {
		t.Fatal("the token's relay saw no Hello")
	}
	n.mu.Lock()
	dials := append([]string(nil), n.dials...)
	n.mu.Unlock()
	for _, d := range dials {
		if d != vmName+":443" {
			t.Fatalf("the link dialled %s; every dial: %v", d, dials)
		}
	}
}

// Plan 103 (B3.6): a code typed without its relay goes to the default, the Hub's, which did not make it and refuses
// it. The same code typed again with its relay differs from what was tried only by the relay: that is enough to try
// again, and the link reads link.yaml before every dial, so the code goes to the relay the file names now.
func TestACorrectedPairingTokenIsTriedAtTheRelayItNames(t *testing.T) {
	n := newMoveNet(t)
	hub, vm := n.relay(t, hubName), n.relay(t, vmName)
	vm.mu.Lock()
	vm.codes["ABCDEFGHJK"] = "groopy-new"
	vm.mu.Unlock()

	m := testMachine(t)
	if _, err := m.Pair("ABCDE-FGHJK"); err != nil { // the code alone: no relay line, so the link dials the Hub's
		t.Fatal(err)
	}
	keys, err := m.Keys()
	if err != nil {
		t.Fatal(err)
	}
	_, kr := team(t, 1)
	b := startBoxOn(t, m.Store(), keys, kr, "127.0.0.1:1", n.tune(pairPoll))
	waitFor(t, "the Hub's relay to refuse the code", func() bool { return hub.hellos.Load() == 1 })

	if _, err := m.Pair("ABCDE-FGHJK@" + vmName); err != nil {
		t.Fatal(err)
	}
	var st State
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if st, _ = b.store.LoadState(); st.Box == "groopy-new" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the corrected token was not tried at its relay within 2 s: link.yaml %+v", st)
		}
	}
	if st.Relay != "wss://"+vmName+"/link" || hub.hellos.Load() != 1 || vm.hellos.Load() != 1 {
		t.Fatalf("link.yaml %+v; %d Hellos at the Hub's relay, %d at the token's: want one each", st, hub.hellos.Load(), vm.hellos.Load())
	}
}
