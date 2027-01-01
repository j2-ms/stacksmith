"""Check the manual Server policy with a clock controlled at each boundary."""
import copy
import sys
from types import ModuleType
from unittest.mock import Mock, patch

# Load the exact invocation without calling main(), opening a lock or
# contacting Docker. The lock module is not available on Windows.
if sys.platform == "win32":
    sys.modules["fcntl"] = ModuleType("fcntl")
p = ModuleType("server_update")
exec(compile(sys.stdin.read(), "server-update", "exec"), vars(p))
deadline = 4_000_000_000_123_456_789


def run(expires_during, healthy=True):
    calls, journal = [], {}
    now = deadline - 1

    def event(name):
        nonlocal now
        calls.append(name)
        if expires_during == name:
            now = deadline

    def save(component, record):
        assert component == "portainer"
        journal[component] = copy.deepcopy(record)
        event("save")

    def compose(action, *args):
        assert args[-1] == "portainer"
        event(action)

    updater = object.__new__(p.ServerUpdater)
    updater.state = lambda name: copy.deepcopy(journal.get(name, {}))
    updater.core_container = Mock(return_value={
        "Id": p.BACKED_UP_CONTAINER, "Image": p.BACKED_UP_IMAGE, "State": {"Running": True},
        "Config": {"Image": "portainer/portainer-ce:latest", "Labels": {"com.docker.compose.config-hash": "hash"}},
    })
    updater.docker = Mock()
    updater.docker.image.return_value = {"Id": "next"}
    updater.server_version = Mock()
    updater.wait_core = Mock(return_value=healthy)
    updater.clean_images = Mock()
    with (patch.object(p.time, "time_ns", side_effect=lambda: now),
          patch.object(p.CoreUpdater, "save", side_effect=save),
          patch.object(p.CoreUpdater, "compose", side_effect=compose)):
        try:
            updater.run()
        except SystemExit as exc:
            assert exc.code == 79 and expires_during in ("pull", "save")
            assert calls == (["pull"] if expires_during == "pull" else ["pull", "save"])
            return
        except p.Error:
            assert expires_during == "up" and not healthy
            assert journal["portainer"]["pending"]["phase"] == "failed"
            return
    assert expires_during == "up" and healthy
    assert calls == ["pull", "save", "up", "save", "save"]
    assert "pending" not in journal["portainer"]


run("pull")
run("save")
run("up")
run("up", healthy=False)
