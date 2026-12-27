package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"time"
)

// Func is a job handler. It must be idempotent: after a crash it may run again.
type Func func(ctx context.Context, payload json.RawMessage) error

// registry is the only list of job types. The API accepts exactly these.
var registry = map[string]Func{
	"echo":  echo,
	"sleep": sleep,
	"flaky": flaky,
}

// Lookup returns the handler for a job type.
func Lookup(name string) (Func, bool) {
	fn, ok := registry[name]
	return fn, ok
}

// decode rejects unknown fields so typos in payloads fail loudly.
func decode(payload json.RawMessage, v any) error {
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

func echo(_ context.Context, _ json.RawMessage) error { return nil }

type sleepArgs struct {
	Seconds float64 `json:"seconds"`
}

func sleep(ctx context.Context, payload json.RawMessage) error {
	var a sleepArgs
	if err := decode(payload, &a); err != nil {
		return fmt.Errorf("sleep: invalid payload: %w", err)
	}
	if a.Seconds < 0 || a.Seconds > 30 {
		return errors.New("sleep: seconds must be between 0 and 30")
	}
	t := time.NewTimer(time.Duration(a.Seconds * float64(time.Second)))
	defer t.Stop()
	select {
	case <-t.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

type flakyArgs struct {
	FailProbability float64 `json:"fail_probability"`
}

func flaky(_ context.Context, payload json.RawMessage) error {
	var a flakyArgs
	if err := decode(payload, &a); err != nil {
		return fmt.Errorf("flaky: invalid payload: %w", err)
	}
	if a.FailProbability < 0 || a.FailProbability > 1 {
		return errors.New("flaky: fail_probability must be between 0 and 1")
	}
	if rand.Float64() < a.FailProbability {
		return errors.New("simulated failure")
	}
	return nil
}
