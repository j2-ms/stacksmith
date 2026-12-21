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

	"github.com/MichaelSchmidle/stacksmith-core/internal/discovery"
	"github.com/MichaelSchmidle/stacksmith-core/internal/plan"
	"github.com/MichaelSchmidle/stacksmith-core/internal/state"
)

const root = "/srv/iron-proxy"
const account = "stacksmith-iron"
const network = "stacksmith_iron_clients"
const container = "stacksmith_iron_proxy"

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

func identity() (int, int, error) {
	u, e := user.Lookup(account)
	if e != nil {
		return 0, 0, errors.New("create the dedicated stacksmith-iron system user and matching private group first")
	}
	uid, e1 := strconv.Atoi(u.Uid)
	gid, e2 := strconv.Atoi(u.Gid)
	group, e3 := user.LookupGroup(account)
	if e1 != nil || e2 != nil || e3 != nil || group.Gid != u.Gid || uid <= 0 || gid <= 0 {
		return 0, 0, errors.New("expected a non-root stacksmith-iron user with matching private group")
	}
	return uid, gid, nil
}

func Plan(ctx context.Context, s discovery.Snapshot, target string) (Change, error) {
	var c Change
	if err := ctx.Err(); err != nil {
		return c, err
	}
	if target != "init" && target != "verify" {
		return c, errors.New("choose egress init or verify")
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
	c.Impact = plan.Impact{
		Changes: []string{}, Restarts: []string{}, Downtime: "None",
		Preserves:    []string{"Existing trust anchors, policy, Docker resources and system trust"},
		Recovery:     "Retain the private CA with your protected backups. Rotate only through a separate client migration.",
		Verification: []string{"CA validity, matching private key, policy identity and permissions"},
	}
	if target == "init" {
		if c.Existing == "" {
			for _, v := range s.Containers {
				if v.Name == container || slices.Contains(v.Networks, network) {
					return c, errors.New("existing Iron deployment detected; preserve its configuration and trust anchor")
				}
			}
			c.Impact.Changes = append(c.Impact.Changes, "Create "+root+" with a private CA and an example.com smoke-test policy")
		}
		c.Impact.Preserves = append(c.Impact.Preserves, fmt.Sprintf("Portainer deployment stays manual. IRON_PROXY_CONFIG_DIR=%s IRON_PROXY_UID=%d IRON_PROXY_GID=%d", root, uid, gid))
		return c, nil
	}
	if c.Existing == "" {
		return c, errors.New("no prepared Iron configuration to verify")
	}
	c.ProxyID, err = topology(s)
	if err != nil {
		return c, err
	}
	c.Impact.Verification = append(c.Impact.Verification, "Check proxy health and network membership", fmt.Sprintf("Through Iron, HTTPS GET %s%s must return 200 and %s%s must return 403", c.Probe.Host, c.Probe.Allowed, c.Probe.Host, c.Probe.Denied))
	return c, nil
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
		if err = install(ctx, gid); err != nil {
			return err
		}
	}
	existing, probe, pool, err := current(gid)
	if err != nil {
		return err
	}
	if c.Existing != "" && (existing != c.Existing || probe != c.Probe) {
		return errors.New("Iron files or probes changed; re-plan")
	}
	if c.Target == "init" {
		return nil
	}
	addr, err := address(ctx, c.ProxyID)
	if err != nil {
		return err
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
