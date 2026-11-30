package main

import (
	"bytes"
	"context"
	"errors"
	"testing"

	"github.com/albievan/cactustrade/internal/app"
)

func TestPrintDeployCheck(t *testing.T) {
	var out bytes.Buffer
	err := printDeployCheck(context.Background(), &out, func(context.Context) (app.DeployCheck, error) {
		return app.DeployCheck{Checked: 2}, nil
	})
	if err != nil || out.String() != "not trading: 2 account(s) checked; no agent is trading and no order is in flight\n" {
		t.Fatalf("idle: %q %v", out.String(), err)
	}
	out.Reset()
	err = printDeployCheck(context.Background(), &out, func(context.Context) (app.DeployCheck, error) {
		return app.DeployCheck{Busy: true, Checked: 2, Reasons: []string{"Demo (a1): the agent is running and NYSE is open until 21:00 UTC"}}, nil
	})
	if !errors.Is(err, errTrading) || out.String() != "trading: Demo (a1): the agent is running and NYSE is open until 21:00 UTC\n" {
		t.Fatalf("busy: %q %v", out.String(), err)
	}
	boom := errors.New("db down")
	if err := printDeployCheck(context.Background(), &out, func(context.Context) (app.DeployCheck, error) { return app.DeployCheck{}, boom }); !errors.Is(err, boom) {
		t.Fatalf("error: %v", err)
	}
}
