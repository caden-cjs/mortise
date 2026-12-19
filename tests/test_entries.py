"""Process-level acceptance; use the official Python MCP client, not handcrafted RPC."""
import asyncio
import copy
import importlib.util
import json
import os
from pathlib import Path
import subprocess
import tempfile
from threading import Thread
from http.server import ThreadingHTTPServer
import unittest

from mcp import ClientSession, StdioServerParameters
from mcp.client.stdio import stdio_client

ROOT = Path(__file__).resolve().parents[1]
BIN = os.environ["MORTISE_BIN"]
spec = importlib.util.spec_from_file_location("catalog_fixture", ROOT / "examples/catalog/service.py")
fixture = importlib.util.module_from_spec(spec)
spec.loader.exec_module(fixture)


class EntryTest(unittest.IsolatedAsyncioTestCase):
    async def test_cli_and_stdio(self):
        with tempfile.TemporaryDirectory() as tmp:
            token = Path(tmp) / "service-token"
            token.write_text("test-reader")
            requests = []
            parent = fixture.handler(token)
            class Counted(parent):
                def do_GET(self):
                    requests.append(self.path)
                    super().do_GET()
            httpd = ThreadingHTTPServer(("127.0.0.1", 0), Counted)
            thread = Thread(target=httpd.serve_forever, daemon=True)
            thread.start()
            try:
                config = json.loads((ROOT / "examples/catalog/mortise.json").read_text())
                config["origin"] = "http://127.0.0.1:%s" % httpd.server_port
                extra = copy.deepcopy(config["capabilities"][0])
                extra["id"] = "media.alternate_status"
                config["capabilities"].append(extra)  # No adapter, CLI or server code change.
                manifest = Path(tmp) / "mortise.json"
                manifest.write_text(json.dumps(config))
                args = ["-config", str(manifest)]
                env = dict(os.environ, MORTISE_TOKEN="test-reader")
                def cli(*rest, status=0):
                    r = subprocess.run([BIN, *args, *rest], env=env, check=False,
                                       capture_output=True, text=True, timeout=8)
                    self.assertEqual(r.returncode, status, r.stderr + r.stdout)
                    return json.loads(r.stdout)

                async with stdio_client(StdioServerParameters(command=BIN, args=[*args, "mcp"],
                                                              env={"MORTISE_TOKEN": "test-reader"})) as (rx, tx):
                    async with ClientSession(rx, tx) as session:
                        init = await session.initialize()
                        self.assertEqual(init.protocolVersion, "2025-06-18")
                        # Direct invocation is not authorized by knowing the ID.
                        token.write_text("different-reader")
                        direct = await session.call_tool("media.ingest_status", {"show": "demo"})
                        denied = cli("call", "media.ingest_status", '{"show":"demo"}', status=1)
                        self.assertTrue(direct.isError)
                        self.assertEqual(denied, direct.structuredContent)
                        self.assertEqual(denied["error"]["code"], "FORBIDDEN")
                        token.write_text("test-reader")
                        tools = (await session.list_tools()).tools
                        cli_tools = cli("list")
                        self.assertEqual([t.name for t in tools], [t["name"] for t in cli_tools])
                        self.assertEqual(len(tools), 2)
                        for t in tools:
                            self.assertEqual(t.inputSchema, cli("describe", t.name)["inputSchema"])
                            got = await session.call_tool(t.name, {"show": "demo"})
                            result = cli("call", t.name, '{"show":"demo"}')
                            self.assertFalse(got.isError)
                            self.assertEqual(result, got.structuredContent)
                            self.assertEqual(result["data"]["verifiedEpisodes"], 10)
                        before = len(requests)
                        for bad in ({}, {"show": 10}, {"show": "demo", "url": "not-allowed"}):
                            got = await session.call_tool(t.name, bad)
                            result = cli("call", t.name, json.dumps(bad), status=1)
                            self.assertTrue(got.isError)
                            self.assertEqual(result, got.structuredContent)
                            self.assertEqual(result["error"]["code"], "INVALID_ARGUMENT")
                        self.assertEqual(len(requests), before, "invalid arguments reached the service")
                        # Revoke at the authoritative service; do not restart MCP or change the catalog.
                        token.write_text("")
                        got = await session.call_tool(t.name, {"show": "demo"})
                        result = cli("call", t.name, '{"show":"demo"}', status=1)
                        self.assertTrue(got.isError)
                        self.assertEqual(result, got.structuredContent)
                        self.assertEqual(result["error"]["code"], "FORBIDDEN")
                        self.assertEqual(len(requests), before + 2)
            finally:
                httpd.shutdown()
                httpd.server_close()
                thread.join(2)


if __name__ == "__main__":
    unittest.main()
