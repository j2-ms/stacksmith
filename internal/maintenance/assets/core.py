# Stacksmith Core policy extension. This code runs after the embedded legacy
# implementation's definitions but before its main(). Timer execution never
# upgrades the server. Only the CLI supplies a backup-verified server image ID.
class CoreUpdater(Updater):
    def run(self, *, check=False):
        expected = BACKED_UP_IMAGE
        if self.state("portainer").get("pending"):
            raise Error("pending Portainer migration requires manual recovery")
        if expected:
            if self.state("traefik").get("pending") or self.state("agent").get("pending"):
                raise Error("resolve outstanding maintenance before a server update")
            self.core_update("portainer", check=check)
            return
        if "core" in self.config and self.state("traefik").get("pending"):
            self.traefik(check=check)
        if self.state("agent").get("pending"):
            if check or not WITH_AGENT:
                raise Error("pending agent recovery")
            self.recover_agent()
        self.traefik(check=check)
        if WITH_AGENT:
            self.agent(check=check)

    def core_container(self, service, *, missing=False):
        c = super().core_container(service, missing=missing)
        if service == "portainer" and (not c or c["Image"] != BACKED_UP_IMAGE or c["Id"] != BACKED_UP_CONTAINER):
            raise Error("server identity no longer matches verified backup")
        return c

Updater = CoreUpdater
