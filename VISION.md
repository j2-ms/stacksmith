# Vision for Stacksmith

I have a Linux host with Docker, a Tailscale connection and a way for
Traefik to get a trusted certificate. I want to sign in to Portainer over
HTTPS on my own host. Stacksmith should get me there with less work than
editing environment files, creating a Docker network and starting Compose
projects by hand.

## My first host

I install the CLI with one command that stays the same across releases.
I run `stacksmith setup` from my usual login. I choose whether to run
Portainer here or connect this Docker host to a Server I already use.
Stacksmith checks what my choice needs before asking for credentials.
If something is missing, it tells me what I need, how to check it and
where to pick up again.

When I run Portainer here, I choose its hostname, which devices can reach
sign-in and how Traefik gets its certificate. I can pick devices by name
and check what access each will have. Stacksmith handles the wiring between
Docker, Traefik and Portainer. It shows me which private settings it will
save and asks separately before starting services. I can correct one answer
without starting over.

I set a temporary password privately and open the address Stacksmith
gives me. I sign in, change the password and verify the Docker hostname
and workloads in Portainer. That’s the first useful result. A running
container alone can’t tell me whether I can sign in from my device.

When I already have a Portainer Server, I decide whether to let it
control Docker here. I can check the private route, register the Agent
once and verify this host and its workloads on that Server.

## Who does what

I use **Portainer** to deploy and manage my applications. **Traefik**
routes requests and serves HTTPS. **Tailscale** connects my devices
privately. **Stacksmith** prepares the host and helps me keep it running.
It can prepare application files for Portainer and connect another Docker
host when I need one. My services keep running when I close the terminal.

The certificate method is my choice. Stacksmith should work with the
methods Traefik supports. Cloudflare is one DNS provider. Setting up HTTPS
must never silently expose Portainer or change who can reach it. The
[setup guide](docs/bootstrap.md) lists the options implemented today.

## Finding a task

Running `stacksmith` shows me the version and the most useful commands.
I can read the help, copy a command and return to the same shell. I use
`--help` for a task and `--verbose` to see what was checked. I should only have
to answer a question when the answer affects the work.

## Coming back

I can remove and reinstall the CLI without losing my services or settings.
It shows me what it recognizes, what it can reuse and what I need to decide.
If a service still depends on the CLI, I find out before removal. When I
return, Stacksmith asks before managing my existing installation again.

I can see which host I’m on, what Stacksmith verified and what still needs
attention. On a host that already runs services, I can record a baseline
without changing who manages them. I can update the CLI without touching
my services, or upgrade services after reviewing downtime and recovery.
When I ask for the current stable CLI, that request authorizes the routine
replacement. If it would affect other work or change the recovery tool,
I decide whether to proceed. I can always ask for a preview first.
After an interruption I can find the last confirmed step before I decide
what to do next.

See [Ubiquitous Language](UBIQUITOUS_LANGUAGE.md) for the words we use
in the CLI, documentation and code.
