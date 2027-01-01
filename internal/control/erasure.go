package control

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"github.com/j2-ms/stacksmith/internal/cliupdate"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/retire"
	"github.com/j2-ms/stacksmith/internal/state"
)

type erasureKey struct{}
type erasure struct{ id, host string }

// WithErasure is an additional decision about an exact reviewed inventory.
// It never supplies the target, expands a different operation or bypasses
// any host, installation, lock, journal or identity check in Apply.
func WithErasure(ctx context.Context, id, host string) context.Context {
	return context.WithValue(ctx, erasureKey{}, erasure{id, host})
}

func checkErasure(ctx context.Context, p plan.Plan) error {
	approval, explicit := ctx.Value(erasureKey{}).(erasure)
	purge := p.Request.Action == "uninstall" && p.Request.Target == "purge"
	if purge != explicit || explicit && (approval.id != p.ID || approval.host != p.Host ||
		approval.host == "" || !p.Matches(approval.id)) {
		return errors.New("Erasure needs a separate decision naming the host and the exact reviewed inventory. Check uninstall all --purge --help.")
	}
	return nil
}

// ErasureDirectory is outside the erasure set. The short suffix is a
// locator only. Creation is exclusive and the complete ID and inventory
// must match before a removal can start. Never accept a supplied path.
func ErasureDirectory(id string) string {
	if !plan.ValidID.MatchString(id) {
		return ""
	}
	return "/root/stacksmith-removal-" + id[:16]
}

// Keep just the approved inventory, never credential contents or individual
// file digests. Include paths aggregated in the plan as well as this plan's
// own files. A private copy can be moved off-host before deciding.
type inventoryRecord struct {
	Review    plan.Plan         `json:"review"`
	Resources retire.Record     `json:"resources"`
	DockerIDs map[string]string `json:"dockerIds,omitempty"`
	Paths     []string          `json:"paths"`
}

func removalInventory(p plan.Plan, c retire.Change) inventoryRecord {
	record := inventoryRecord{Review: p, Resources: c.Record}
	record.Paths = []string{cliupdate.InstalledPath, plans + "/" + p.ID + ".json", plans + "/" + p.ID + ".used", journalPath}
	record.Paths = append(record.Paths, c.Paths()...)
	record.DockerIDs = make(map[string]string)
	for _, item := range c.Services.Containers {
		record.DockerIDs[item.Name] = item.ID
	}
	if network := c.Services.Network; network.Name != "" {
		record.DockerIDs[network.Name] = network.ID
	}
	return record
}

var errRemovalRecord = errors.New("Cannot confirm the private removal record under /root. Check its permissions and free space. Nothing removed.")

func (r inventoryRecord) save() error {
	dir := ErasureDirectory(r.Review.ID)
	if dir == "" || state.NewPrivateDir(dir) != nil || state.WriteJSON(dir+"/review.json", r) != nil {
		return errRemovalRecord
	}
	return r.check(nil)
}

func matchesRecord(path string, value any) bool {
	expected, err := json.MarshalIndent(value, "", "  ")
	stored, readErr := state.Read(path)
	return err == nil && readErr == nil && bytes.Equal(stored, append(expected, '\n'))
}

func (r inventoryRecord) check(started *Receipt) error {
	dir := ErasureDirectory(r.Review.ID)
	if dir == "" || state.CheckPrivateDir(dir) != nil || !matchesRecord(dir+"/review.json", r) {
		return errRemovalRecord
	}
	if _, err := os.Lstat(dir + "/receipt.json"); !errors.Is(err, os.ErrNotExist) {
		return errRemovalRecord
	}
	if started == nil {
		if _, err := os.Lstat(dir + "/started.json"); !errors.Is(err, os.ErrNotExist) {
			return errRemovalRecord
		}
	} else if !matchesRecord(dir+"/started.json", started) {
		return errRemovalRecord
	}
	return nil
}

func (r Receipt) recordErasure(failure *ApplyError) error {
	dir := ErasureDirectory(r.ID)
	if dir == "" || state.CheckPrivateDir(dir) != nil {
		return errRemovalRecord
	}
	name := "/receipt.json"
	if r.Status == "started" {
		name = "/started.json"
	}
	record := struct {
		Receipt
		Detail string `json:"detail,omitempty"`
	}{Receipt: r}
	if failure != nil {
		record.Detail = failure.Detail()
	}
	return state.WriteJSON(dir+name, record)
}

func (e *ApplyError) withRecordError(err error) {
	if err == nil {
		return
	}
	const missing = "The independent removal receipt is unconfirmed"
	e.step += ". " + missing
	if e.StoppedBefore == "dispatch" {
		e.detail = missing
	} else if e.detail != "" {
		e.detail += ". " + missing
	}
	e.cause = errors.Join(e.cause, err)
}
