package instruction

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/smell-of-curry/go-test-bds/gotestbds/viewer"
)

func TestDefaultPullViewerInstructionsWithoutHub(t *testing.T) {
	pull := DefaultPull(nil)
	ctx := context.Background()

	mark, err := pull.DecodeAction("viewerMark", json.RawMessage(`{"phase":"testStart","test":"plain run"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := mark.(*ViewerMark); got.Phase != "testStart" || got.Test != "plain run" {
		t.Fatalf("mark parameters not decoded: %+v", got)
	}
	if err := mark.Run(ctx, nil); err != nil {
		t.Fatalf("hubless mark: %v", err)
	}

	artifacts, err := pull.DecodeAction("pullArtifacts", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := artifacts.Run(ctx, nil); err != nil {
		t.Fatalf("hubless artifact pull: %v", err)
	}
	payload, err := json.Marshal(artifacts.(DataInstruction).Data())
	if err != nil {
		t.Fatal(err)
	}
	if string(payload) != `{"artifacts":[]}` {
		t.Fatalf("artifact payload=%s, want an explicit empty array", payload)
	}

	screenshot, err := pull.DecodeAction("screenshot", json.RawMessage(`{"timeoutMs":15000}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := screenshot.Run(ctx, nil); err == nil || !strings.Contains(err.Error(), "viewer: no subscriber attached") {
		t.Fatalf("explicit hubless screenshot error = %v", err)
	}

	if _, err := pull.DecodeAction("unknown_instruction", nil); err == nil || !strings.Contains(err.Error(), "unregistered instruction") {
		t.Fatalf("unrelated unknown instruction error = %v", err)
	}
}

func TestRegisterViewerReplacesHublessInstructions(t *testing.T) {
	pull := DefaultPull(nil)
	hub := &viewer.Hub{}
	RegisterViewer(pull, hub)

	mark, _ := pull.Instruction("viewerMark")
	artifacts, _ := pull.Instruction("pullArtifacts")
	capture, _ := pull.Instruction("screenshot")
	if mark.(*ViewerMark).hub != hub || artifacts.(*PullArtifacts).hub != hub || capture.(*Screenshot).hub != hub {
		t.Fatal("viewer instructions must use the configured hub")
	}
}
