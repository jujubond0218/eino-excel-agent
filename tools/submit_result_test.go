package tools

import (
	"context"
	"testing"
)

func TestSubmitResultReturnsDirectlyByActualToolName(t *testing.T) {
	info, err := (&submitResultTool{}).Info(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !SubmitResultReturnDirectly[info.Name] {
		t.Fatalf("expected tool %q to return directly, mapping=%#v", info.Name, SubmitResultReturnDirectly)
	}
}
