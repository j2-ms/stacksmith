# Ubiquitous Language

Use these terms consistently in the [operator journey](VISION.md), the
CLI, the guides and the implementation.

## People and software

| Term | Meaning |
| --- | --- |
| **Operator** | The person who prepares or maintains a host. Their usual login, permission to use sudo and Portainer sign-in are separate. |
| **Host** | A Linux machine running Docker. **This host** is where the command runs. Name a remote host explicitly. |
| **Stacksmith** | The CLI that prepares and maintains the host. Installing the CLI puts the command on the host. Setting up services is a separate choice. |
| **Portainer Server** | The web interface and API where the operator manages Docker environments and deploys applications. Say **Portainer** when the distinction from an Agent is clear. |
| **Portainer Agent** | A service that lets a Portainer Server manage Docker on a host. A **combined** installation runs the Server and an Agent on the same host. |
| **Traefik** | The reverse proxy that routes requests to Portainer and applications and serves their HTTPS certificates. |
| **Portainer hostname** | The full DNS name of the Portainer Server, such as `admin.orchard.test`. It resolves to the Server’s Tailscale address. An A record gives the IPv4 address directly. A CNAME points to another hostname. |
| **Sign-in address** | The HTTPS URL for the browser, including any required port. The Portainer hostname is only the name inside that URL. |
| **Docker environment** | The Docker host as it appears in Portainer. Confirm its identity before deploying an app. |
| **DNS provider** | The service that can publish DNS records for a domain. Traefik can use it to prove control of a name when requesting a certificate. Cloudflare is one example. |
| **Administrator device** | A device allowed to reach Portainer’s sign-in page and API. Portainer still authenticates the person. Access to a version check alone grants no sign-in access. |

## Work on a host

| Term | Meaning |
| --- | --- |
| **Set up** | Check a host, save missing private settings with permission, then review and start the selected services if approved. |
| **Connect a host** | Install an Agent for an existing Server. Finish by registering the environment in Portainer and checking that it connects. |
| **Record a baseline** | Save the current setup for comparison. The `adopt` command leaves ownership and running services unchanged. |
| **Prepare an app** | Prepare local files and secrets for the operator to use in Portainer. Portainer deploys the application. |
| **Plan** | A saved proposal for one host. New plans have no decision deadline. Host changes can require a fresh review. |
| **Resume a plan** | `stacksmith resume` lets the operator select an unused review on its original host, recheck it and make a fresh decision. Investigate interrupted changes before another attempt. |
| **Resume management** | On a recognized installation, `stacksmith setup` asks before checking the existing Server over HTTPS. This permission lasts for one check. Ownership, credentials and services stay in place. |
| **Apply** | Carry out the reviewed plan after checking that the host and inputs still match. Signing in with sudo only grants access. |
| **Update Stacksmith** | Request the signed stable CLI on this host. An explicit interactive request authorizes a routine replacement. Changing the recovery tool, affecting saved work or selecting a specific release requires a separate decision. Services and schedules stay in place. |
| **Upgrade services** | Make a one-time change to eligible services on this host. The CLI, application deployments and schedule stay in place. |
| **Schedule** | When routine maintenance may run. Changing a schedule and starting a one-time upgrade are separate decisions. |
