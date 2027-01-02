package base

import (
	"context"
	"errors"
	"net"
	"net/http"

	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
)

// The operator confirms a destination or saves settings before the planner takes
// the host lock. Carry only their identity across that gap. This constraint
// can refuse a request, never authorize it or replace the saved plan checks.
type selectedInputs struct {
	role, path, settings, credential, host, address string
	routingDigest                                   string
}
type selectionKey struct{}

// JoinSettings contains only the public choices needed for the local review.
type JoinSettings struct {
	Server           string
	Routing, Forward bool
	selected         selectedInputs
}

// ReadJoin verifies only the selected local file. Do not resolve the name,
// inspect Docker or contact the Server until the operator has chosen it.
func ReadJoin(ctx context.Context, path string) (JoinSettings, error) {
	if err := ctx.Err(); err != nil {
		return JoinSettings{}, err
	}
	c := Change{Target: "join"}
	if err := c.loadBootstrap(path); err != nil {
		return JoinSettings{}, err
	}
	return JoinSettings{
		Server: c.ServerConfig.Server, Routing: c.ServerConfig.Routing, Forward: c.ServerConfig.Forward,
		selected: selectedInputs{role: c.Target, path: c.path, settings: c.Settings},
	}, ctx.Err()
}

func (j JoinSettings) Reviewed(ctx context.Context, host string) context.Context {
	j.selected.host = host
	return context.WithValue(ctx, selectionKey{}, j.selected)
}

func (s *Setup) selection() selectedInputs {
	return selectedInputs{
		role: s.role, path: SetupFile, host: s.Host, address: s.Address,
		settings: plan.Digest([]byte(s.saved.config)), credential: plan.Digest(s.saved.token),
		routingDigest: s.saved.routingDigest,
	}
}

func (s *Setup) Reviewed(ctx context.Context) context.Context {
	return context.WithValue(ctx, selectionKey{}, s.selection())
}

// Bind newly saved Agent inputs to the contact decision without rereading
// the destination from a file that may have changed since saving.
func (s *Setup) JoinSettings() JoinSettings {
	return JoinSettings{Server: s.Config.Server, Routing: s.Config.Routing, Forward: s.Config.Forward, selected: s.selection()}
}

// CheckJoin runs before even the local inventory. Plan repeats this check
// against the same bytes it uses for the status request and installation.
func CheckJoin(ctx context.Context, path, requested string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c := Change{Target: "join"}
	if err := c.loadBootstrap(path); err != nil {
		return err
	}
	return c.checkJoin(ctx, requested)
}

func (c Change) checkJoin(ctx context.Context, requested string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !ValidServer(requested) {
		return errors.New("Use the full Server name from the selected bootstrap settings or run stacksmith join in a private Linux terminal.")
	}
	if requested != c.ServerConfig.Server {
		return errors.New("The requested Server and the selected bootstrap settings differ. No Server contacted. Check the name and settings file before continuing.")
	}
	if sel, ok := ctx.Value(selectionKey{}).(selectedInputs); ok &&
		(sel.role != c.Target || sel.path != c.path || sel.settings != c.Settings || c.ServerConfig.Forward) {
		return errors.New("Agent settings changed after review. No Server contacted. Check the file and choose the Server again.")
	}
	return nil
}

// Contact the exact name in the validated selection. The dial address comes
// from a single Tailscale IPv4 lookup. The HTTPS authority remains the name.
func (c *Change) checkServer(ctx context.Context, host, requested string, lookup lookupIP, transport func(string) http.RoundTripper) error {
	join := c.Target == "join"
	sel, reviewed := ctx.Value(selectionKey{}).(selectedInputs)
	if join {
		if err := c.checkJoin(ctx, requested); err != nil {
			return err
		}
		if reviewed && sel.host != host {
			return errors.New("The local host name changed. No Server contacted. Check this host and review the destination again.")
		}
		if reviewed && (sel.address != "" && sel.address != c.Address || sel.credential != "" && sel.credential != c.Credential) {
			return errors.New("The Agent address or secret changed after review. No Server contacted. Check this host and review the settings again.")
		}
		if reviewed && sel.routingDigest != "" && sel.routingDigest != c.RoutingToken {
			return errors.New("The routing token changed after review. No Server contacted. Check the private Cloudflare token and review the settings again.")
		}
	} else if reviewed &&
		(sel.role != c.Target || sel.path != c.path || sel.settings != c.Settings ||
			sel.credential != c.Credential || sel.host != host || sel.address != c.Address) {
		return errors.New("The Server or its private inputs changed after review. Check the files and start setup again.")
	}
	name := c.ServerConfig.Server
	phase := "Checking DNS for " + name
	progress.Report(ctx, phase)
	done := progress.Wait(ctx, phase)
	address, err := resolveServer(ctx, name, c.Address, join, lookup)
	done()
	if err != nil {
		return err
	}
	c.ServerAddress = address
	if !join {
		return nil
	}
	progress.Report(ctx, "Checking Portainer status on "+name+" without credentials")
	defer progress.Wait(ctx, "Checking the connection to Portainer")()
	c.Version, err = readVersion(ctx, name, transport(net.JoinHostPort(address, "443")))
	return err
}

// FollowUp holds local instructions from the verified change. The CLI keeps
// them out of machine receipts and journals. Never reread mutable settings
// after installation to choose a login destination.
type FollowUp struct {
	LoginURL, AgentAddress string
	Loopback, Forwarded    bool
	PasswordEntered        bool
	Browsers               []string
}

func (c Change) FollowUp() FollowUp {
	var next FollowUp
	switch c.Target {
	case "server", "combined":
		next.LoginURL = "https://" + c.ServerConfig.authority()
		next.Loopback = c.ServerConfig.AdminAccess == Loopback
		for _, d := range c.ServerConfig.Devices {
			next.Browsers = append(next.Browsers, d.Name)
		}
		if c.Target == "combined" {
			next.AgentAddress = "portainer_agent:9001"
		}
	case "join":
		next.AgentAddress = net.JoinHostPort(c.Address, "9001")
		next.Forwarded = c.ServerConfig.Forward
	}
	return next
}
