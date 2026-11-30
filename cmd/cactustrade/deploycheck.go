package main

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/albievan/cactustrade/internal/adapters/calendar"
	"github.com/albievan/cactustrade/internal/adapters/system"
	"github.com/albievan/cactustrade/internal/app"
)

// errTrading is deploy-check's answer "trading now": deploy.sh tells it from a failure by
// the exit code (exitTrading).
var errTrading = errors.New("trading now")

// exitTrading is the exit code of `cactustrade deploy-check` when an account is trading.
const exitTrading = 3

// deployCheckCmd says whether a new version may be deployed now (R58): it reads the database
// and the market calendar only (no broker, no server) and prints one line per account that
// is trading. deploy.sh --upgrade runs it in the running container before anything changes.
func deployCheckCmd(ctx context.Context, getenv func(string) string, out io.Writer) error {
	cfg, err := loadConfig(nil, getenv)
	if err != nil {
		return err
	}
	store, err := openStore(ctx, cfg)
	if err != nil {
		return err
	}
	defer store.Close()
	cal, err := calendar.New()
	if err != nil {
		return err
	}
	return printDeployCheck(ctx, out, func(ctx context.Context) (app.DeployCheck, error) {
		return app.CheckDeploy(ctx, store, cal, system.Clock{})
	})
}

func printDeployCheck(ctx context.Context, out io.Writer, check func(context.Context) (app.DeployCheck, error)) error {
	c, err := check(ctx)
	if err != nil {
		return err
	}
	if !c.Busy {
		_, err := fmt.Fprintf(out, "not trading: %d account(s) checked; no agent is trading and no order is in flight\n", c.Checked)
		return err
	}
	for _, r := range c.Reasons {
		if _, err := fmt.Fprintf(out, "trading: %s\n", r); err != nil {
			return err
		}
	}
	return errTrading
}
