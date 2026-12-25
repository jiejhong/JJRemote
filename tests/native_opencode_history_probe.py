#!/usr/bin/env python3
"""Read-only existing-session acceptance against synthetic native OpenCode 2.0.29."""
import argparse
import json
import os
import pathlib
import sqlite3
import subprocess
import tempfile
import threading
import uuid
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from native_opencode_probe import seed, RetryDirectory

MARKERS = ("JJ-NATIVE-ATTACH-SEED", "JJ-NATIVE-ATTACH-SECOND")

class Provider(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def do_POST(self):
        if self.path != "/v1/chat/completions":
            self.send_error(404)
            return
        try:
            body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
            messages = [item["content"] for item in body["messages"] if item.get("role") == "user"]
            text = messages[-1] if isinstance(messages[-1], str) else "".join(
                item.get("text", "") for item in messages[-1]
            )
            assert text in MARKERS and body["model"] == "fixture-reply"
            assert body["stream"] and not body.get("tools") and not self.headers.get("Authorization")
        except (KeyError, ValueError, AssertionError, IndexError, TypeError):
            self.send_error(400)
            return
        self.send_response(200)
        self.send_header("Content-Type", "text/event-stream")
        self.end_headers()
        ident = "chatcmpl_" + uuid.uuid4().hex
        for choices in [
            [{"index": 0, "delta": {"role": "assistant", "content": text + "-PONG"}, "finish_reason": None}],
            [{"index": 0, "delta": {}, "finish_reason": "stop"}],
        ]:
            chunk = {"id": ident, "object": "chat.completion.chunk", "created": 1,
                     "model": "fixture-reply", "choices": choices}
            self.wfile.write(("data: " + json.dumps(chunk) + "\n\n").encode())
            self.wfile.flush()
        self.wfile.write(b"data: [DONE]\n\n")
        self.wfile.flush()

def main():
    args = argparse.ArgumentParser()
    args.add_argument("--opencode", required=True, type=lambda x: str(pathlib.Path(x).resolve()))
    opts = args.parse_args()
    repo = pathlib.Path(__file__).resolve().parent.parent
    provider = ThreadingHTTPServer(("127.0.0.1", 0), Provider)
    threading.Thread(target=provider.serve_forever, daemon=True).start()
    try:
        with RetryDirectory(prefix="jjremote-native-oc-history-") as tmp:
            base = pathlib.Path(tmp).resolve() / "oc-history-fixture"
            profile = base / "profile"
            profile.mkdir(parents=True)
            for sub in ("home", "tmp", "home/config", "home/data", "home/state", "home/cache"):
                (profile / sub).mkdir()
            ids = []
            for index, marker in enumerate(MARKERS):
                work = base / f"workspace-{index}"
                work.mkdir()
                ids.append(seed(opts.opencode, profile, work, provider.server_port, marker))
            assert len(set(ids)) == 2
            paths = list(profile.rglob("opencode.db"))
            assert len(paths) == 1
            dbpath = paths[0].resolve()
            assert dbpath.is_relative_to(profile)
            # OpenCode is already stopped. Checkpoint ONLY the temporary synthetic
            # fixture to enable the read-only immutable observer; never checkpoint a
            # personal or running profile.
            conn = sqlite3.connect(dbpath)
            try:
                assert conn.execute("PRAGMA wal_checkpoint(TRUNCATE)").fetchone()[0] == 0
            finally:
                conn.close()
            env = os.environ.copy()
            env.update({"JJREMOTE_OC_HISTORY_FIXTURE_DIR": str(dbpath.parent),
                        "JJREMOTE_OC_HISTORY_FIXTURE_ID": ids[0],
                        "JJREMOTE_OC_HISTORY_FIXTURE_SECOND_ID": ids[1]})
            subprocess.run(["go", "test", "./internal/discovery", "-run",
                            "^TestOpenCodeHistoryActualNativeFixture$", "-count=1", "-v"],
                           cwd=repo, env=env, check=True)
    finally:
        provider.shutdown()
        provider.server_close()

if __name__ == "__main__":
    main()
