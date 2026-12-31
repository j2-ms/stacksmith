package base

import (
	"context"
	"errors"

	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

func writeNew(ctx context.Context, path string, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return state.WriteNew(path, data)
}

type installStep struct {
	name string
	run  func() error
}

// Keep completed and uncertain work distinct. No later step, including a
// forwarding change, can run after cancellation or an unconfirmed result.
func install(ctx context.Context, steps []installStep) error {
	last := "No installation step confirmed."
	for _, step := range steps {
		progress.Step(ctx, step.name)
		if ctx.Err() != nil {
			return progress.Failure(last + " Stopped before " + step.name)
		}
		if err := step.run(); err != nil {
			message := last + " Could not confirm " + step.name
			if reason, ok := errors.AsType[progress.Failure](err); ok {
				message += ". " + reason.Error()
			}
			return progress.Failure(message)
		}
		last = "Confirmed " + step.name + "."
	}
	return nil
}

func (c Change) steps(ctx context.Context, dns, agent string) []installStep {
	var steps []installStep
	add := func(name string, run func() error) { steps = append(steps, installStep{name, run}) }
	if c.routing() {
		step := "Docker filter installation"
		if c.FilterExisting {
			step = "Docker filter check"
		}
		add(step, func() error { return installFilter(ctx, c) })
		if c.Target == "filter" {
			return steps
		}
		services := "Traefik"
		if c.Target != "join" {
			services += " and Portainer Server"
		}
		add(services+" startup", func() error { return provision(ctx, c, dns, agent) })
	}
	cfg, v := c.ServerConfig, c.Version
	if c.Target != "join" {
		add("Portainer HTTPS verification", func() error {
			return waitFor(ctx, 30, func() bool {
				var err error
				v, err = serverVersion(ctx, cfg.Server, c.ServerAddress)
				if err == nil && cfg.AdminAccess == Loopback {
					local, err := versionAt(ctx, cfg.authority(), AdminListener)
					return err == nil && local == v
				}
				return err == nil
			}, "Inspect DNS, certificates, listeners and status access before adoption")
		})
	}
	if c.agent() {
		add("Portainer Agent startup", func() error {
			current, err := serverVersion(ctx, cfg.Server, c.ServerAddress)
			if err != nil || current != v {
				return progress.Failure("Check the Server version. Agent startup did not begin")
			}
			return startAgent(ctx, v, agent, c)
		})
		if c.Target == "join" && cfg.Forward {
			add("private Tailscale forwarding", func() error { return forwardAgent(ctx) })
		}
	}
	add("saving the status URL", func() error {
		return writeNew(ctx, root+"/status-url", []byte("https://"+cfg.Server+"/api/status\n"))
	})
	return steps
}
