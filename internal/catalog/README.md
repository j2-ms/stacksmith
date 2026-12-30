# Stacksmith service descriptors

Place `stacksmith.yml` next to `docker-compose.yml` and `.env.example` under a service ID such as `paperless/` in a reviewed catalogue checkout. Those three files contribute to the plan digest. Local checkouts can be searched together. An ID present in two catalogues needs an explicit choice of checkout for preparation.

Run `stacksmith catalog`. Type a name, ID or requirement to search or enter a displayed number to read the input names. After reading inputs you can choose another app from the same list. Enter finishes. A new search reads the selected sources again. Type `*` to clear a search. If files changed, search again and review the new selection. Stacksmith does not try a different source for that selection.

On Linux, answer **y** when asked to review file preparation for a new app. Verify the source, credentials policy, volumes and owner before approving preparation. Preparation verifies managed files. The receipt gives you a command to check them again. Deployment, operator inputs and runtime health remain separate checks. Workstations only browse and read inputs.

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

## Read the declarations

```sh
stacksmith secrets list paperless --catalog /srv/catalogue
```

This reads the catalogue without checking the host. Supply operator inputs
privately. Generated secret **names** identify what a new deployment needs.
Each directory variable shows its intended Linux path and numeric UID and
GID. A proposed handoff can appear even when no files exist.

With `--json`, `directoryVariables` pairs each name with its path, `uid`
and `gid`. The `directories` list still contains just the paths. Read
`fileStatus` to distinguish `proposed` from `verified`. An app with only
operator inputs or no variables returns `none` for both commands. There
is no private handoff to generate or verify for that app. A proposed
handoff lists `managedFiles` under `unchecked`. Missing files cause
`verify` to fail. Deployment and runtime health stay unchecked even
after successful verification.

## Private handoff on Linux

1. **For new deployments only**, review the planned paths, variables, capabilities and ownership. For a migration, preserve existing credentials, paths and volumes. [Adoption records a baseline](../../docs/operators.md#baseline-a-host). It does not migrate data. Never substitute fresh values in an existing database or encryption setup.
2. Apply on the target Docker host. For declared secrets or directories, the CLI creates a private service directory with mode 0700. The generated `secrets.env` file (0600) contains any requested random hex values, key prefixes and bind path assignments. The CLI never prints secret values. Preserve this file with encrypted recovery credentials.
3. Supply the handoff privately through Portainer's environment file loader or Compose's `--env-file`, together with the remaining inputs listed by the plan and non-secret defaults from the template. Avoid exposing secrets through logs or history. Where applicable, match the runtime UID/GID to the declared bind directory owner (1000:1000 for Paperless, 10001:10001 for Tallyport and Tapkeeper). Bind individual data directories only. The service parent and secrets file must stay private. Validate permissions separately for user namespace remapping or rootless Docker.
4. Run `sudo stacksmith verify paperless --catalog /srv/catalogue` on the target or use `verify paperless --host compute` with the catalogue path on that host. This checks declared directory owners and modes, the private handoff and its format. Missing files, unsafe permissions, hardlinked secrets and conflicting handoffs need review. Preserve any data before recovery. Verify actual deployment, secret use and runtime health separately in Portainer.
