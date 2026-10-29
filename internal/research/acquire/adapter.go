package acquire

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// UnavailableAdapter makes unsupported live collection an explicit coverage gap.
// It never opens a network connection or invents a document.
type UnavailableAdapter struct{ Method Method }

func (a UnavailableAdapter) Acquire(_ context.Context, task Task) (Result, error) {
	if !validTask(task) || task.Method != a.Method {
		return Result{}, errors.New("invalid acquisition task")
	}
	return Result{Failures: []RetrievalFailure{{
		ID:        fmt.Sprintf("%s:%s:%s:%s", task.Method, task.IssuerRef, task.Kind, task.AsOf.UTC().Format(time.RFC3339Nano)),
		IssuerRef: task.IssuerRef, Method: task.Method, Code: "LIVE_ACQUISITION_NOT_CONFIGURED",
		Detail:      "No permitted live source adapter is configured; manual evidence review required.",
		AttemptedAt: task.AsOf.UTC(), Synthetic: true,
	}}}, nil
}

type Runner struct {
	APIFeed        Adapter
	DirectDocument Adapter
	WebDiscovery   Adapter
}

func NewMockRunner() Runner {
	return Runner{APIFeed: UnavailableAdapter{Method: APIFeed}, DirectDocument: UnavailableAdapter{Method: DirectDocument}, WebDiscovery: UnavailableAdapter{Method: WebDiscovery}}
}

func (r Runner) Acquire(ctx context.Context, task Task) (Result, error) {
	if !validTask(task) {
		return Result{}, errors.New("invalid acquisition task")
	}
	var adapter Adapter
	switch task.Method {
	case APIFeed:
		adapter = r.APIFeed
	case DirectDocument:
		adapter = r.DirectDocument
	case WebDiscovery:
		adapter = r.WebDiscovery
	}
	if adapter == nil {
		return Result{}, errors.New("acquisition method not configured")
	}
	return adapter.Acquire(ctx, task)
}

func validTask(task Task) bool {
	return task.IssuerRef != "" && task.Period != "" && task.Kind != "" && !task.AsOf.IsZero() && validMethod(task.Method)
}
