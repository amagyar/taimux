package monitor

import "testing"

func TestParseInputKeyboardAndSGRMouse(t *testing.T) {
	// Keyboard: arrows, Ctrl+K, Enter, runes, Esc.
	raw := []byte("\x1b[A\x1b[B\x0b\rwa\x1b[5~\x1b[6~\x1b[Z")
	evs, consumed := ParseInput(raw)
	if consumed != len(raw) {
		t.Fatalf("consumed = %d, want %d", consumed, len(raw))
	}
	wantKeys := []Key{KeyUp, KeyDown, KeyCtrlK, KeyEnter, KeyRune, KeyRune, KeyPgUp, KeyPgDn, KeyBacktab}
	if len(evs) != len(wantKeys) {
		t.Fatalf("got %d events (%+v), want %d", len(evs), evs, len(wantKeys))
	}
	for i, wk := range wantKeys {
		if evs[i].Key != wk {
			t.Errorf("event[%d].Key = %v, want %v", i, evs[i].Key, wk)
		}
	}
	if evs[4].Rune != 'w' || evs[5].Rune != 'a' {
		t.Fatalf("unexpected runes: %q %q", evs[4].Rune, evs[5].Rune)
	}

	// SGR mouse press, release, wheel up, wheel down.
	mouseRaw := []byte("\x1b[<0;12;5M\x1b[<0;12;5m\x1b[<64;30;10M\x1b[<65;30;10M")
	mevs, mConsumed := ParseInput(mouseRaw)
	if mConsumed != len(mouseRaw) || len(mevs) != 4 {
		t.Fatalf("mouse parse failed: consumed=%d events=%+v", mConsumed, mevs)
	}
	if mevs[0].Mouse != MousePress || mevs[0].MouseButton != 0 || mevs[0].MouseCol != 11 || mevs[0].MouseRow != 4 {
		t.Fatalf("unexpected mouse press: %+v", mevs[0])
	}
	if mevs[1].Mouse != MouseRelease || mevs[1].MouseCol != 11 || mevs[1].MouseRow != 4 {
		t.Fatalf("unexpected mouse release: %+v", mevs[1])
	}
	if mevs[2].Mouse != MouseWheelUp || mevs[2].MouseCol != 29 || mevs[2].MouseRow != 9 {
		t.Fatalf("unexpected wheel up: %+v", mevs[2])
	}
	if mevs[3].Mouse != MouseWheelDown {
		t.Fatalf("unexpected wheel down: %+v", mevs[3])
	}

	// Unknown CSI sequences are silently ignored without stalling subsequent keys.
	unknownRaw := []byte("\x1b[99;2u\x1b[?1;2cq")
	uevs, uConsumed := ParseInput(unknownRaw)
	if uConsumed != len(unknownRaw) || len(uevs) != 1 || uevs[0].Key != KeyRune || uevs[0].Rune != 'q' {
		t.Fatalf("expected unknown CSI ignored and 'q' parsed, got consumed=%d events=%+v", uConsumed, uevs)
	}

	// Incomplete trailing CSI sequence is left unconsumed.
	partial := []byte("j\x1b[<0;12")
	pevs, pConsumed := ParseInput(partial)
	if pConsumed != 1 || len(pevs) != 1 || pevs[0].Rune != 'j' {
		t.Fatalf("expected partial CSI left unconsumed, got consumed=%d events=%+v", pConsumed, pevs)
	}
}
