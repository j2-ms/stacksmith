// Package egress prepares the catalogue's explicit Iron Proxy and verifies
// its access policy. It never starts a stack, attaches clients or installs trust.
package egress

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"os"
	"os/user"
	"slices"
	"strconv"
	"time"

	"github.com/j2-ms/stacksmith/internal/discovery"
	"github.com/j2-ms/stacksmith/internal/plan"
	"github.com/j2-ms/stacksmith/internal/progress"
	"github.com/j2-ms/stacksmith/internal/state"
)

const root = "/srv/iron-proxy"
const account = "stacksmith-iron"
const directoryMode = 0750
const fileMode = 0440
const network = "stacksmith_iron_clients"
const container = "stacksmith_iron_proxy"

var ErrAccountMissing = errors.New("create the dedicated stacksmith-iron system user and matching private group first")

var ErrAccountMismatch = errors.New("expected a non-root stacksmith-iron user with matching private group")

//go:embed policy.yaml
var initialPolicy []byte

type Change struct {
	Impact   plan.Impact
	Target   string
	UID, GID int
	Existing string
	ProxyID  string
	Probe    Probe
}

// FollowUp carries only local deployment instructions or the exact pair
// of successful tests. Never infer either from a remote receipt.
type FollowUp struct {
	Deployment []string
	Probe      Probe
}

func (c Change) FollowUp() FollowUp {
	if c.Target == "verify" {
		return FollowUp{Probe: c.Probe}
	}
	outcome := "Created the Iron Proxy files. Keep an encrypted backup of the directory."
	if c.Existing != "" {
		outcome = "Iron Proxy files verified. Certificate authority and policy unchanged."
	}
	return FollowUp{Deployment: []string{
		outcome, "Check the container user and group before deploying in Portainer.",
		"IRON_PROXY_CONFIG_DIR=" + root, fmt.Sprintf("IRON_PROXY_UID=%d", c.UID), fmt.Sprintf("IRON_PROXY_GID=%d", c.GID),
		"When the proxy is healthy, review the test destinations", "sudo stacksmith egress verify --plan",
	}}
}

func identity() (int, int, error) {
	u, e := user.Lookup(account)
	if e != nil {
		return 0, 0, ErrAccountMissing
	}
	uid, e1 := strconv.Atoi(u.Uid)
	gid, e2 := strconv.Atoi(u.Gid)
	group, e3 := user.LookupGroup(account)
	if e1 != nil || e2 != nil || e3 != nil || group.Gid != u.Gid || uid <= 0 || gid <= 0 {
		return 0, 0, ErrAccountMismatch
	}
	return uid, gid, nil
}

func ValidateTarget(target string) error {
	if target != "init" && target != "verify" {
		return errors.New("Use egress init to prepare Iron Proxy files or egress verify to test a deployed proxy.")
	}
	return nil
}

func Plan(ctx context.Context, s discovery.Snapshot, target string) (Change, error) {
	var c Change
	if err := ctx.Err(); err != nil {
		return c, err
	}
	if err := ValidateTarget(target); err != nil {
		return c, err
	}
	if !s.Docker || s.OS != "linux" {
		return c, errors.New("egress requires a complete inventory on the Linux Docker host")
	}
	uid, gid, err := identity()
	if err != nil {
		return c, err
	}
	c = Change{Target: target, UID: uid, GID: gid}
	if err = state.CheckPath("/srv", false); err != nil {
		return c, err
	}
	if _, err = os.Lstat(root); !errors.Is(err, os.ErrNotExist) {
		c.Existing, c.Probe, _, err = current(gid)
		if err != nil {
			return c, err
		}
	}
	if target == "init" {
		if c.Existing == "" {
			for _, v := range s.Containers {
				if v.Name == container || slices.Contains(v.Networks, network) {
					return c, errors.New("existing Iron deployment detected; preserve its configuration and trust anchor")
				}
			}
		}
	} else {
		if c.Existing == "" {
			return c, errors.New("No Iron Proxy files found in " + root + ". For a new proxy, review egress init. For an existing proxy, locate its original files and signing key.")
		}
		c.ProxyID, err = topology(s)
		if err != nil {
			return c, err
		}
	}
	c.Impact = c.impact()
	return c, nil
}

func (c Change) impact() plan.Impact {
	i := plan.Impact{
		Changes: []string{}, Restarts: []string{}, Downtime: "None",
		Preserves:    []string{"Existing trust anchors, policy, Docker resources and system trust"},
		Recovery:     "Retain the private CA with your protected backups. Rotate only through a separate client migration.",
		Verification: []string{"CA validity, matching private key, policy identity and permissions"},
	}
	if c.Target == "init" {
		i.Preserves = append(i.Preserves, fmt.Sprintf("Portainer deployment stays manual. IRON_PROXY_CONFIG_DIR=%s IRON_PROXY_UID=%d IRON_PROXY_GID=%d", root, c.UID, c.GID))
		if c.Existing != "" {
			return i.WithResult(c.FollowUp().Deployment...)
		}
		i.Changes = []string{"Create a private certificate authority and example.com test policy in " + root,
			fmt.Sprintf("Set root ownership on the directory (%04o) and files (%04o). The %s group (GID %d) can read the signing key.", directoryMode, fileMode, account, c.GID)}
		return i.WithReview(i.Changes[0], i.Changes[1], "Back up these files securely. Deployment and client trust stay unchanged.")
	}
	i.Changes = []string{"Send two HTTPS GET requests through Iron Proxy. The proxy or destination may log them.",
		"Expect HTTP 200 from https://" + c.Probe.Host + c.Probe.Allowed,
		"Expect HTTP 403 from https://" + c.Probe.Host + c.Probe.Denied}
	i.Verification = append(i.Verification, "Check proxy health and network membership. Test each client's isolation separately.")
	lines := append(i.Changes, "No policy or trust changes. Client isolation needs a separate test.")
	return i.WithReviewChecks(lines, []string{i.Verification[0], "Check proxy health and network membership."})
}

func Apply(ctx context.Context, c Change) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if c.Target != "init" && c.Target != "verify" {
		return errors.New("invalid egress operation")
	}
	uid, gid, err := identity()
	if err != nil || uid != c.UID || gid != c.GID {
		return errors.New("Iron identity changed")
	}
	if c.Target == "init" && c.Existing == "" {
		progress.Step(ctx, "Creating the private Iron Proxy signing key and test policy")
		if err = install(ctx, gid); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return progress.Failure("Could not finish preparing Iron Proxy. Preserve any files in " + root + " and check permissions before continuing")
		}
	}
	existing, probe, pool, err := current(gid)
	if err != nil {
		return progress.Failure("Could not verify the Iron Proxy files. Preserve the original signing key and check the file permissions and test settings")
	}
	if c.Existing != "" && (existing != c.Existing || probe != c.Probe) {
		return progress.Failure("Iron Proxy files or test destinations changed. Check the settings before a new review")
	}
	if c.Target == "init" {
		return nil
	}
	addr, err := address(ctx, c.ProxyID)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return progress.Failure("Check the internal Iron Proxy client bridge and its private IPv4 address. No requests sent")
	}
	return verify(ctx, probe, pool, addr)
}

func newCA(now time.Time) (cert, key []byte, err error) {
	private, err := rsa.GenerateKey(rand.Reader, 4096)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	t := &x509.Certificate{
		SerialNumber: serial.Add(serial, big.NewInt(1)), Subject: pkix.Name{CommonName: "Stacksmith Iron Proxy CA"},
		NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(10, 0, 0),
		BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, t, t, &private.PublicKey, private)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(private)}), nil
}

func trust(cert, key []byte, now time.Time) (*x509.CertPool, error) {
	pair, e := tls.X509KeyPair(cert, key)
	if e != nil || len(pair.Certificate) != 1 {
		return nil, errors.New("expected matching Iron key and CA certificate")
	}
	ca, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil || !ca.IsCA || ca.CheckSignatureFrom(ca) != nil || now.Before(ca.NotBefore) || !now.Before(ca.NotAfter) {
		return nil, errors.New("invalid or expired Iron CA")
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	return pool, nil
}

func current(gid int) (string, Probe, *x509.CertPool, error) {
	var probe Probe
	files, err := readFiles(gid)
	if err != nil {
		return "", probe, nil, err
	}
	pool, err := trust(files["ca.crt"], files["ca.key"], time.Now())
	if err != nil {
		return "", probe, nil, err
	}
	probe, err = decode(files["probes.json"])
	return plan.Digest(files), probe, pool, err
}
