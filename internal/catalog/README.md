# Stacksmith service descriptors

Place `stacksmith.yml` next to `docker-compose.yml` and `.env.example` under a service ID such as `paperless/` in a reviewed catalogue checkout. Those three files contribute to the plan digest. Local checkouts can be searched together. An ID present in two catalogues needs an explicit choice of checkout for preparation.

```yaml
schemaVersion: 1
name: Paperless-ngx
access: private
backup: paperless-export
requires: [private-https]
inputs: [PAPERLESS_HOSTNAME, PAPERLESS_UID, PAPERLESS_GID]
directories:
  - name: consume
    variable: PAPERLESS_CONSUME_DIR
    uid: 1000
    gid: 1000
secrets:
  - variable: PAPERLESS_DB_PASSWORD
    bytes: 32
```

This abbreviated example illustrates the [schema](stacksmith.schema.json). Every variable must be unique and appear in both Compose and the template. The loader rejects unknown fields, multiple documents, aliases, custom tags, unexpected file types, unsafe paths and oversized inputs. Access, backup strategy and capabilities are review metadata. They do not install software, grant permissions, schedule backups or execute hooks. Review actual application definitions before deployment.

## Private handoff on Linux

1. **For new deployments only**, review the planned paths, variables, capabilities and ownership. For an existing deployment, preserve the existing credentials, paths and volume names through adoption. Never substitute fresh values in an existing database or encryption setup.
2. Apply on the target Docker host. The CLI creates a private service directory with mode 0700. The generated `secrets.env` file (0600) contains fresh independent random hex values, any declared key prefix and the generated bind path assignments. The CLI does not print these values. Preserve this file with encrypted recovery credentials.
3. Supply the handoff privately through Portainer's environment file loader or Compose's `--env-file`, together with the remaining inputs listed by the plan and non-secret defaults from the template. Avoid exposing secrets through logs or history. Where applicable, match the runtime UID/GID to the declared bind directory owner (1000:1000 for Paperless, 10001:10001 for Tallyport and Tapkeeper). Bind individual data directories only. The service parent and secrets file must stay private. Validate permissions separately for user namespace remapping or rootless Docker.
4. Replanning verifies local resources and leaves existing secrets intact. Missing or conflicting file sets, unsafe permissions, hardlinked secrets and changed descriptors with incompatible handoffs require operator review. If interrupted, inspect incomplete state and securely preserve any data before recovery. A local preparation check does not establish runtime health, actual secret use or application reachability.

To validate a catalogue, run `STACKSMITH_TEST_CATALOG=/absolute/checkout go test -count=1 ./internal/catalog` from Core. This reads descriptors and templates and uses temporary test resources. It never runs Compose or reads deployment environment files.
