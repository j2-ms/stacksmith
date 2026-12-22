import contextlib
import io
import json
import runpy
import subprocess
import unittest
from pathlib import Path
from unittest.mock import patch


class RemoteProbeTest(unittest.TestCase):
    def test_socket_markers_and_unknown_serve_sections(self):
        identifier = "a" * 64
        sources = ["/", "/var", "/var/run", "/run", "/private/docker.sock", "/private/data"]
        item = {"Id": identifier, "Config": {"Labels": {"com.docker.compose.project.working_dir": ""}},
                "NetworkSettings": {"Networks": {"_": {}}},
                "Mounts": [{"Source": s, "Destination": "/private/mount"} for s in sources]}

        def run(args, **kwargs):
            if args[1] == "ps":
                output = identifier
            elif args[1] == "inspect":
                output = json.dumps(item)
            elif args[1] == "status":
                output = '{"BackendState":"Running","TailscaleIPs":[]}'
            elif args[1] == "serve":
                output = '{"Foreground":{"session":{"AllowFunnel":{"host:9001":true}}}}'
            else:
                raise FileNotFoundError
            return subprocess.CompletedProcess(args, 0, output.encode())

        result = io.StringIO()
        with patch("subprocess.run", run), patch("os.open", side_effect=FileNotFoundError), \
                patch("os.O_NOFOLLOW", 0, create=True), patch("os.O_NONBLOCK", 0, create=True), \
                contextlib.redirect_stdout(result):
            runpy.run_path(str(Path(__file__).with_name("observe.py")))
        self.assertNotIn("/private", result.getvalue())
        observation = json.loads(result.getvalue())
        mounts = observation["containers"][0]["Mounts"]
        self.assertEqual([m.get("Source") for m in mounts], sources[:4] + ["/docker.sock", None])
        self.assertIn("tailscale", observation)
        self.assertNotIn("serve", observation)
