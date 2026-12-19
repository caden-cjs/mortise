"""Standalone read-only fixture. This file is not imported by Mortise."""
import argparse
import hmac
import json
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit


def handler(token_file):
    class Handler(BaseHTTPRequestHandler):
        def log_message(self, *args):
            pass  # Query strings and credentials do not belong in demo logs.

        def do_GET(self):
            path = urlsplit(self.path)
            try:
                token = Path(token_file).read_text(encoding="utf8").strip()
            except OSError:
                token = ""
            if not token or not hmac.compare_digest(
                self.headers.get("Authorization", ""), "Bearer " + token
            ):
                self.send_error(403)
                return
            if path.path != "/media/status" or parse_qs(path.query).get("show") != ["demo"]:
                self.send_error(404)
                return
            data = json.dumps({"status": "succeeded", "data": {"show": "demo", "verifiedEpisodes": 10, "source": "fixture"}}).encode()
            self.send_response(200)
            self.send_header("Content-Type", "application/json")
            self.send_header("Content-Length", str(len(data)))
            self.end_headers()
            self.wfile.write(data)

    return Handler


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--token-file", required=True)
    p.add_argument("--port", type=int, default=18791)
    args = p.parse_args()
    ThreadingHTTPServer(("127.0.0.1", args.port), handler(args.token_file)).serve_forever()
