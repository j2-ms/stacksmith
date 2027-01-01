package base

import (
	"bytes"
	"errors"
)

// ManagedDefinition reuses setup's templates and selection rules. The caller
// must establish the role and access mode from the live project. In particular,
// never rebuild the device list from old bootstrap answers.
func ManagedDefinition(service, role string, loopback, legacy bool) ([]byte, error) {
	if role != "server" && role != "combined" && role != "agent" || loopback && legacy ||
		role == "agent" && (loopback || legacy || service != "traefik") {
		return nil, errors.New("Cannot identify the managed project and access mode.")
	}
	switch service {
	case "traefik":
		var cfg Config
		if loopback {
			cfg.AdminAccess = Loopback
		}
		return cfg.traefikCompose()
	case "portainer":
		data, err := serverCompose(role == "combined")
		if err != nil || !legacy {
			return data, err
		}
		// Through v0.3, .env had no listener or logo authority overrides,
		// and status ranges did not repeat the administrator list. Keep
		// the exact live grants and the private file intact on these hosts.
		for _, pair := range [][2]string{
			{"${PORTAINER_ADMIN_AUTHORITY:?Set management host and optional port}", "${PORTAINER_HOSTNAME:?Set a private management hostname}"},
			{"${PORTAINER_ADMIN_ENTRYPOINT:?Set the management listener}", "websecure-tailscale"},
			{"${PORTAINER_ADMIN_RANGES:?Set administrator addresses}", "${PORTAINER_ADMIN_RANGES:?Set administrator IPs or CIDRs}"},
			{"${PORTAINER_STATUS_RANGES:?Set status clients}", "${PORTAINER_ADMIN_RANGES},${PORTAINER_STATUS_RANGES:?Set maintenance host CIDRs}"},
		} {
			if bytes.Count(data, []byte(pair[0])) != 1 {
				return nil, errors.New("Cannot preserve the legacy Portainer access rules.")
			}
			data = bytes.Replace(data, []byte(pair[0]), []byte(pair[1]), 1)
		}
		return data, nil
	}
	return nil, errors.New("Unknown managed Compose service.")
}
