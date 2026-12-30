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
| **Management hostname** | The DNS name the operator chooses for Portainer. The **sign-in address** includes HTTPS and any required port. |
| **DNS provider** | The service that can publish DNS records for a domain. Traefik can use it to prove control of a name when requesting a certificate. Cloudflare is one example. |
| **Administrator device** | A device allowed to reach Portainer’s sign-in page and API. Portainer still authenticates the person. Access to a version check alone grants no sign-in access. |

## Work on a host

| Term | Meaning |
| --- | --- |
| **Set up** | Check a host, save missing private settings with permission, then review and start the selected services if approved. |
| **Connect a host** | Install an Agent for an existing Server. Finish by registering the environment in Portainer and checking that it connects. |
| **Record a baseline** | Save the current setup for comparison. The `adopt` command leaves ownership and running services unchanged. |
| **Prepare an app** | Prepare local files and secrets for the operator to use in Portainer. Portainer deploys the application. |
| **Plan** | A saved proposal for one host. The operator can review it now or return to it before it expires. |
| **Resume** | Recheck one unexpired plan from the original host and ask for a new decision. Interrupted changes require investigation before another attempt. |
| **Apply** | Carry out the reviewed plan after checking that the host and inputs still match. Signing in with sudo only grants access. |
| **Update Stacksmith** | Replace the CLI on this host. Services and their schedules stay in place. |
| **Upgrade services** | Make a one-time change to eligible services on this host. The CLI, application deployments and schedule stay in place. |
| **Schedule** | When routine maintenance may run. Changing a schedule and starting a one-time upgrade are separate decisions. |
