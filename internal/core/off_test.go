package core

import (
	"context"
	"strings"
	"testing"
)

// A switched-off service: calls are denied with a clear reason, it allows
// nothing (search, handles, files), and switching it on restores all of it.
func TestServiceOff(t *testing.T) {
	e, a, _ := keyRig(t)
	if err := call(e, "k1", "api", "/items/1"); err != nil {
		t.Fatalf("on: %v", err)
	}
	if err := e.S.SetServiceOff("", a.ID, true); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/items/1"); err == nil || !strings.Contains(err.Error(), "switched off") {
		t.Fatalf("off call: %v", err)
	}
	ctx := WithKey(context.Background(), "k1")
	svc, _ := e.Service(ctx, "api")
	if svc.Off == 0 {
		t.Fatal("off not stored")
	}
	if ops, _ := e.AllowedOps(ctx, svc, "", ""); len(ops) != 0 {
		t.Fatalf("off service lists ops: %+v", ops)
	}
	if e.StillAllowed(ctx, "api", "GET", "/items/1", nil) {
		t.Fatal("handle reads still allowed while off")
	}
	// Switching off again keeps when it went off; a stranger can't switch it.
	at := svc.Off
	e.S.SetServiceOff("", a.ID, true)
	if again, _ := e.Service(ctx, "api"); again.Off != at {
		t.Fatalf("off time moved: %d -> %d", at, again.Off)
	}
	if err := e.S.SetServiceOff("someone-else", a.ID, false); err == nil {
		t.Fatal("another owner switched it on")
	}
	// Saving the settings doesn't switch it on.
	svc.Description = "edited"
	if err := e.S.SaveService(svc); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/items/1"); err == nil {
		t.Fatal("saving settings switched it on")
	}
	if err := e.S.SetServiceOff("", a.ID, false); err != nil {
		t.Fatal(err)
	}
	if err := call(e, "k1", "api", "/items/1"); err != nil {
		t.Fatalf("on again: %v", err)
	}
}
