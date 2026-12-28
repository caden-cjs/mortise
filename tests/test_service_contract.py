"""End-to-end service contract checks through Mortise CLI and MCP."""
import json
import os
from pathlib import Path
import subprocess
import tempfile
from threading import Thread
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import unittest

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

ROOT = Path(__file__).resolve().parents[1]
BIN = os.environ["MORTISE_BIN"]


class ServiceContractTest(unittest.IsolatedAsyncioTestCase):
    async def test_cli_mcp_auth_validation_and_revocation(self):
        with tempfile.TemporaryDirectory(prefix="mortise-service-contract-") as tmp:
            token_file = Path(tmp) / "token"
            token_file.write_text("fixture-reader-only", encoding="utf-8")
            requests = []

            class Handler(BaseHTTPRequestHandler):
                def log_message(self, *_args):
                    pass

                def do_GET(self):
                    requests.append((self.path, self.headers.get("Authorization")))
                    token = token_file.read_text(encoding="utf-8").strip()
                    if not token or self.headers.get("Authorization") != "Bearer " + token:
                        self.send_error(403)
                        return
                    if self.path != "/media/status?show=demo":
                        self.send_error(404)
                        return
                    body = json.dumps({"status": "succeeded", "data": {
                        "show": "demo", "verifiedEpisodes": 10, "source": "fixture",
                    }}).encode()
                    self.send_response(200)
                    self.send_header("Content-Type", "application/json")
                    self.send_header("Content-Length", str(len(body)))
                    self.end_headers()
                    self.wfile.write(body)

            server = ThreadingHTTPServer(("127.0.0.1", 0), Handler)
            thread = Thread(target=server.serve_forever, daemon=True)
            thread.start()
            try:
                config = json.loads((ROOT / "examples/catalog/mortise.json").read_text(encoding="utf-8"))
                config["origin"] = "http://127.0.0.1:%d" % server.server_port
                manifest = Path(tmp) / "mortise.json"
                manifest.write_text(json.dumps(config), encoding="utf-8")
                prefix = ["-config", str(manifest)]

                def cli(*args, token="fixture-reader-only", exit_status=0, extra_env=None):
                    env = os.environ.copy()
                    env.pop("MORTISE_TOKEN", None)
                    env.pop("MORTISE_NETWORK_PSK", None)
                    if token is not None:
                        env["MORTISE_TOKEN"] = token
                    if extra_env:
                        env.update(extra_env)
                    result = subprocess.run([BIN, *prefix, *args], env=env,
                                            capture_output=True, text=True, timeout=8)
                    self.assertEqual(result.returncode, exit_status, result.stderr + result.stdout)
                    return json.loads(result.stdout)

                async with stdio_client(StdioServerParameters(
                    command=BIN, args=[*prefix, "mcp"],
                    env={"MORTISE_TOKEN": "fixture-reader-only"},
                )) as (rx, tx):
                    async with ClientSession(rx, tx) as session:
                        await session.initialize()
                        tools = (await session.list_tools()).tools
                        self.assertEqual([tool.name for tool in tools], ["media.ingest_status"])
                        described = cli("describe", "media.ingest_status")
                        self.assertEqual(described["inputSchema"], tools[0].inputSchema)

                        before = len(requests)
                        missing = cli("call", "media.ingest_status", '{"show":"demo"}',
                                      token=None, exit_status=1,
                                      extra_env={"MORTISE_NETWORK_PSK": "ab" * 32})
                        self.assertEqual(missing["error"]["code"], "UNAUTHORIZED")
                        self.assertEqual(len(requests), before)

                        for invalid in ({}, {"show": None}, {"show": 7},
                                        {"show": "demo", "extra": True}, {"show": "x" * 8193}):
                            result = cli("call", "media.ingest_status", json.dumps(invalid), exit_status=1)
                            self.assertEqual(result["error"]["code"], "INVALID_ARGUMENT")
                            got = await session.call_tool("media.ingest_status", invalid)
                            self.assertTrue(got.isError)
                            self.assertEqual(got.structuredContent, result)
                        self.assertEqual(len(requests), before, "invalid parameters reached service")

                        good = cli("call", "media.ingest_status", '{"show":"demo"}')
                        got = await session.call_tool("media.ingest_status", {"show": "demo"})
                        self.assertFalse(got.isError)
                        self.assertEqual(got.structuredContent, good)
                        self.assertEqual(good["status"], "succeeded")
                        self.assertEqual(good["data"]["verifiedEpisodes"], 10)
                        self.assertEqual(requests[-1], ("/media/status?show=demo", "Bearer fixture-reader-only"))

                        before_revoke = len(requests)
                        token_file.write_text("", encoding="utf-8")
                        revoked_mcp = await session.call_tool("media.ingest_status", {"show": "demo"})
                        revoked_cli = cli("call", "media.ingest_status", '{"show":"demo"}', exit_status=1)
                        self.assertTrue(revoked_mcp.isError)
                        self.assertEqual(revoked_mcp.structuredContent, revoked_cli)
                        self.assertEqual(revoked_cli["error"]["code"], "FORBIDDEN")
                        self.assertEqual(len(requests), before_revoke + 2)
            finally:
                server.shutdown()
                server.server_close()
                thread.join(2)


if __name__ == "__main__":
    unittest.main()
