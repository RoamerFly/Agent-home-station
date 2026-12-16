"""Retired speech endpoint. No legacy request may reach a provider."""
import json
import re
import sys

FRAME_LIMIT = 8 * 1024 * 1024


class Wire:
    def __init__(self, incoming, outgoing):
        self.incoming, self.outgoing = incoming, outgoing

    def read(self):
        line = self.incoming.readline(FRAME_LIMIT + 1)
        if not line:
            raise EOFError()
        if not line.endswith("\n") or len(line.encode("utf8")) > FRAME_LIMIT:
            raise ValueError("frame_limit")
        value = json.loads(line)
        if not isinstance(value, dict):
            raise ValueError("invalid_protocol")
        return value

    def write(self, value):
        raw = json.dumps(value, ensure_ascii=False, separators=(",", ":"))
        if len(raw.encode("utf8")) + 1 > FRAME_LIMIT:
            raise ValueError("frame_limit")
        self.outgoing.write(raw + "\n")
        self.outgoing.flush()

    def serve(self):
        initialized = False
        while True:
            try:
                request = self.read()
            except EOFError:
                return
            if "id" not in request:
                continue
            try:
                if request.get("jsonrpc") != "2.0":
                    raise ValueError("invalid_protocol")
                method = request.get("method")
                if method == "initialize":
                    initialized = True
                    result = {"protocolVersion": "2025-06-18", "capabilities": {"tools": {}},
                              "serverInfo": {"name": "speech", "version": "0.3.6"}}
                elif method == "ping" and initialized:
                    result = {}
                elif method == "tools/list" and initialized:
                    result = {"tools": []}
                elif method == "tools/call" and initialized:
                    result = {"ok": False, "error": "speech_plugin_migration_required",
                              "message": "旧语音入口已退役，请在 station-speech 重新登记声线，或选择 audio-cpp 离线语音。"}
                else:
                    raise ValueError("method_unavailable")
            except (ValueError, KeyError, TypeError, LookupError, AttributeError, RecursionError) as error:
                code = str(error)
                result = {"ok": False, "error": code if re.fullmatch(r"[a-z_]{1,96}", code) else "invalid_request_or_page"}
            self.write({"jsonrpc": "2.0", "id": request["id"], "result": result})


if __name__ == "__main__":
    sys.stdin.reconfigure(encoding="utf8")
    sys.stdout.reconfigure(encoding="utf8")
    Wire(sys.stdin, sys.stdout).serve()
