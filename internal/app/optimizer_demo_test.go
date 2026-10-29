package app

import (
	"reflect"
	"strings"
	"testing"
)

func TestOptimizerDemoIsFrozenSyntheticResearchOnly(t *testing.T) {
	one, err := BuildOptimizerDemo()
	if err != nil {
		t.Fatal(err)
	}
	two, err := BuildOptimizerDemo()
	if err != nil || !reflect.DeepEqual(one, two) {
		t.Fatalf("demo changed between evaluations: %v", err)
	}
	if !one.Synthetic || one.RecommendationAllowed || one.OrdersAllowed || one.Result.RecommendationAllowed || !one.Result.Synthetic || one.Result.InputSHA256 == "" || one.Result.ResultSHA256 == "" || one.Result.InputSHA256 == one.Result.ResultSHA256 {
		t.Fatalf("unsafe or unreproducible demo: %+v", one)
	}
	if !strings.Contains(one.Label, "HYPOTHETICAL") || !strings.Contains(one.CaptureRef, "synthetic") || one.AsOf.IsZero() || one.Horizon.IsZero() {
		t.Fatalf("demo provenance unclear: %+v", one)
	}
}
