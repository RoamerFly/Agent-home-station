"""Windows owner entry. The managed parser receives only opaque file references."""
import argparse
import base64
from hashlib import sha256
import http.client
from io import BytesIO
import json
from pathlib import Path
import re
import secrets
import sys
from urllib.parse import urlsplit
import wave

sys.path.insert(0, str(Path(__file__).resolve().parent))
import main
from owner_io import select_file


def identify(data, mode):
    if mode == "image":
        if data.startswith(b"\x89PNG\r\n\x1a\n"):
            return "image/png"
        if data.startswith(b"\xff\xd8\xff"):
            return "image/jpeg"
        if data.startswith((b"GIF87a", b"GIF89a")):
            return "image/gif"
        if data.startswith(b"RIFF") and data[8:12] == b"WEBP":
            return "image/webp"
        raise ValueError("unsupported_image")
    with wave.open(BytesIO(data)) as wav:
        if not wav.getnframes() or wav.getcomptype() != "NONE":
            raise ValueError("invalid_wav")
        if mode == "transcribe" and (wav.getnchannels(), wav.getsampwidth(), wav.getframerate()) != (1, 2, 16000):
            raise ValueError("asr_requires_mono_pcm16_16000")
        if len(wav.readframes(wav.getnframes())) != wav.getnframes()*wav.getnchannels()*wav.getsampwidth():
            raise ValueError("incomplete_wav")
    return "audio/wav"


def endpoint(settings, route):
    url = settings.get(route + "_endpoint")
    if not isinstance(url, str) or not url or any(ord(c) < 33 or c == "\\" for c in url):
        raise ValueError("endpoint_required")
    parsed = urlsplit(url)
    if (not parsed.hostname or parsed.username is not None or parsed.fragment or parsed.port == 0
            or not (parsed.scheme == "https" or parsed.scheme == "http" and parsed.hostname in ("127.0.0.1", "::1"))):
        raise ValueError("require_https_or_loopback")
    return parsed


def stream_result(data):
    text, finish, usage = [], None, None
    for line in data.decode("utf-8-sig").splitlines():
        if not line.startswith("data:"):
            continue
        value = line[5:].strip()
        if value == "[DONE]":
            break
        part = json.loads(value)
        if part.get("error"):
            raise ValueError("audio_review_provider_failed")
        if part.get("usage"):
            usage = part["usage"]
        choices = part.get("choices", [])
        if not choices:
            continue
        if len(choices) != 1 or finish is not None:
            raise ValueError("audio_review_response_invalid")
        delta = choices[0].get("delta", {})
        if "tool_calls" in delta or "function_call" in delta:
            raise ValueError("audio_review_response_invalid")
        if delta.get("content"):
            text.append(delta["content"])
        finish = choices[0].get("finish_reason")
    return dict(choices=[dict(message={"content": "".join(text)}, finish_reason=finish)], usage=usage)


def multipart(model, data):
    boundary = secrets.token_hex(24)
    prefix = (f'--{boundary}\r\nContent-Disposition: form-data; name="model"\r\n\r\n{model}\r\n'
              f'--{boundary}\r\nContent-Disposition: form-data; name="file"; filename="audio.wav"\r\n'
              'Content-Type: audio/wav\r\n\r\n').encode()
    return "multipart/form-data; boundary=" + boundary, prefix + data + f"\r\n--{boundary}--\r\n".encode()


def send(target, key, packet, files, asr_format):
    def fill(value):
        if isinstance(value, list):
            return [fill(item) for item in value]
        if isinstance(value, dict):
            if set(value) == {"$media_ref"}:
                ref = value["$media_ref"]
                expected, data = files[ref["media_ref"]]
                if expected != ref:
                    raise ValueError("media_changed")
                return "data:" + ref["mime"] + ";base64," + base64.b64encode(data).decode()
            return {name: fill(item) for name, item in value.items()}
        return value

    upload = packet["route"] == "transcription" and asr_format == "multipart"
    if upload:
        content_type, payload = multipart(packet["body"]["model"], files["source1"][1])
    else:
        content_type, payload = "application/json", json.dumps(fill(packet["body"]), ensure_ascii=False).encode()
    headers = {"Content-Type": content_type}
    if key:
        if not isinstance(key, str) or not key.isascii() or not key.isprintable():
            raise ValueError("invalid_service_key")
        headers["Authorization"] = "Bearer " + key
    transport = http.client.HTTPSConnection if target.scheme == "https" else http.client.HTTPConnection
    connection = transport(target.hostname, target.port, timeout=packet["timeout_seconds"])
    try:
        path = (target.path or "/") + ("?" + target.query if target.query else "")
        connection.request("POST", path, payload, headers)
        response = connection.getresponse()
        if not 200 <= response.status < 300:
            raise ValueError("provider_http_" + str(response.status))
        raw = response.read(packet["max_bytes"] + 1)
        if len(raw) > packet["max_bytes"]:
            raise ValueError("provider_response_too_large")
        if response.headers.get_content_type() == "text/event-stream":
            result = stream_result(raw)
        else:
            result = json.loads(raw)
        if upload and isinstance(result, dict) and not result.get("error"):
            return dict(output=dict(text=result.get("text")), usage=result.get("usage"))
        return result
    finally:
        connection.close()


def execute(argv, interactive):
    options = argparse.ArgumentParser(prog="Tool.exe", description="向自己配置的服务提交选定的本机媒体")
    options.add_argument("--config", type=Path, required=True)
    actions = options.add_subparsers(dest="mode", required=True)
    for mode in ("image", "audio", "transcribe"):
        command = actions.add_parser(mode)
        command.add_argument("files", type=Path, nargs="+" if mode == "image" else 1)
        command.add_argument("--timeout-seconds", type=int)
        if mode != "transcribe":
            command.add_argument("--prompt")
            command.add_argument("--max-tokens", type=int)
        if mode == "image":
            command.add_argument("--thinking", action=argparse.BooleanOptionalAction)
            command.add_argument("--reasoning-effort", choices=["low", "high", "max"])
    args = {k: v for k, v in vars(options.parse_args(argv)).items() if v is not None}
    settings = json.loads(args.pop("config").read_text("utf-8-sig"))
    mode = args.pop("mode")
    route = {"image": "vision", "audio": "audio_review", "transcribe": "asr"}[mode]
    target = endpoint(settings, route)
    key = settings.get(route + "_key", "")
    config = {k: settings[k] for k in ("vision_backend", "vision_model", "asr_model", "audio_review_model",
                                     "max_tokens", "thinking", "reasoning_effort") if k in settings}
    if mode == "transcribe" and (settings.get("asr_backend", "remote") != "remote"
                                 or settings.get("asr_format", "json") not in ("json", "multipart")):
        raise ValueError("unsupported_asr_backend")
    if interactive:
        print("所选文件将发送到", target.scheme + "://" + target.netloc, "服务可能计费。")
        if input("输入 YES 继续 ").strip() != "YES":
            raise KeyboardInterrupt
    files = {}
    for index, path in enumerate(args.pop("files"), 1):
        data = path.read_bytes()
        ref = dict(media_ref=f"source{index}", mime=identify(data, mode), sha256=sha256(data).hexdigest(), version=1)
        files[ref["media_ref"]] = ref, data
    usage = {"source": "unknown"}

    def request(packet):
        nonlocal usage
        reply = send(target, key, packet, files, settings.get("asr_format", "json"))
        if isinstance(reply, dict):
            usage = main.observation.usage_from(reply)
        return reply

    if mode == "image":
        args["images"] = [ref for ref, _ in files.values()]
        result = main.observation.observe(args, config, request)
    else:
        args["audio"] = files["source1"][0]
        if mode == "audio":
            args.setdefault("prompt", "客观描述这段音频中能听到的内容。")
            result = main.audio_observation.observe(args, config, request)
        else:
            result = main.transcription.transcribe(args, config, {}, lambda method, packet: request(packet))
    result.setdefault("usage", usage)
    if key and key in json.dumps(result, ensure_ascii=False):
        raise ValueError("provider_reflected_secret")
    return result


def prompt():
    mode = {"1": "image", "2": "transcribe", "3": "audio"}.get(
        input("1 图片观察   2 语音转写   3 音频观察\n请选择 ").strip())
    if not mode:
        raise KeyboardInterrupt
    print("请选择服务配置文件")
    config = select_file(False, "json", "模型服务配置", "*.json")
    media = (select_file(False, "png", "图片", "*.png;*.jpg;*.jpeg;*.gif;*.webp") if mode == "image"
             else select_file(False, "wav", "音频", "*.wav"))
    return ["--config", config, mode, media]


if __name__ == "__main__":
    interactive = len(sys.argv) == 1
    try:
        result = execute([str(v) for v in prompt()] if interactive else sys.argv[1:], interactive)
    except (KeyboardInterrupt, EOFError):
        sys.exit(1)
    except Exception as exc:
        code = str(exc) if isinstance(exc, ValueError) else ""
        result = dict(ok=False, error=code if re.fullmatch("[a-z0-9_]{1,96}", code) else "media_request_failed")
    print(json.dumps(result, ensure_ascii=False, indent=2 if interactive else None))
    if interactive:
        input("按回车关闭。")
    sys.exit(0 if result.get("ok") else 1)
