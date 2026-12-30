package connect

import (
	"testing"
)

func TestHubSubscribeSendAndIsolation(t *testing.T) {
	h := NewHub()
	subA1, online := h.Subscribe("usr_a", "laptop")
	if !online || !h.IsOnline("usr_a", "laptop") {
		t.Fatal("expected laptop to become online")
	}
	subA2, online := h.Subscribe("usr_a", "phone")
	if !online {
		t.Fatal("expected phone to become online")
	}
	subB, online := h.Subscribe("usr_b", "laptop")
	if !online {
		t.Fatal("expected usr_b laptop to become online")
	}

	// Second tab on same device should not flip becameOnline.
	subA1Tab, became := h.Subscribe("usr_a", "laptop")
	if became {
		t.Fatal("second tab must not report becameOnline=true")
	}

	// SendToDevice isolates by userID.
	if !h.SendToDevice("usr_a", "laptop", Event{Type: "command", Data: []byte(`{"type":"play"}`)}) {
		t.Fatal("expected delivery to usr_a laptop")
	}
	select {
	case evt := <-subA1.Ch:
		if evt.Type != "command" {
			t.Fatalf("unexpected evt: %+v", evt)
		}
	default:
		t.Fatal("subA1 did not receive command")
	}
	select {
	case <-subB.Ch:
		t.Fatal("usr_b must NOT receive usr_a event")
	default:
	}

	// BroadcastExcept skips sender and other users.
	h.BroadcastExcept("usr_a", "laptop", Event{Type: "state_updated", Data: []byte(`{}`)})
	select {
	case evt := <-subA2.Ch:
		if evt.Type != "state_updated" {
			t.Fatalf("unexpected evt: %+v", evt)
		}
	default:
		t.Fatal("subA2 did not receive broadcast")
	}
	select {
	case <-subB.Ch:
		t.Fatal("usr_b must NOT receive usr_a broadcast")
	default:
	}

	// Unsubscribing one tab leaves device online.
	if h.Unsubscribe(subA1Tab) {
		t.Fatal("laptop should still be online with first tab")
	}
	if !h.IsOnline("usr_a", "laptop") {
		t.Fatal("laptop should still be online")
	}
	if !h.Unsubscribe(subA1) {
		t.Fatal("expected laptop to become offline")
	}
	if h.IsOnline("usr_a", "laptop") {
		t.Fatal("laptop should be offline")
	}
}

func TestHubStateAndDisconnect(t *testing.T) {
	h := NewHub()
	sub, _ := h.Subscribe("usr_a", "phone")
	vol := 0.7
	active := h.SetState("usr_a", "phone", PlaybackState{
		TrackID:    "trk_1",
		PositionMS: 12000,
		IsPlaying:  true,
		Volume:     &vol,
	})
	if !active || h.ActiveDevice("usr_a") != "phone" {
		t.Fatal("expected phone to become active")
	}
	snap := h.Snapshot("usr_a")
	if snap["phone"].State == nil || snap["phone"].State.TrackID != "trk_1" || *snap["phone"].State.Volume != 0.7 {
		t.Fatalf("unexpected snapshot: %+v", snap["phone"])
	}
	h.DisconnectDevice("usr_a", "phone")
	select {
	case <-sub.Done():
	default:
		t.Fatal("expected sub.Done() closed after DisconnectDevice")
	}
}
