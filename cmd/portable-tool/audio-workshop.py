"""Owner-selected local WAV job. Host calls continue to use main.py over MCP."""
import argparse
import json
import os
from pathlib import Path
import sys
import tempfile
import wave

sys.path.insert(0, str(Path(__file__).resolve().parent))
from audio_logic import AudioError, MAX_INPUT_BYTES, digest
from main import call


def select_file(save, suggested=""):
    """Windows x64 common file chooser. No shell commands or path interpolation."""
    import ctypes as c

    class OpenFileName(c.Structure):
        _fields_ = [
            ("size", c.c_uint), ("owner", c.c_void_p), ("instance", c.c_void_p),
            ("filter", c.c_wchar_p), ("custom", c.c_void_p), ("max_custom", c.c_uint),
            ("index", c.c_uint), ("file", c.c_wchar_p), ("max_file", c.c_uint),
            ("file_title", c.c_void_p), ("max_title", c.c_uint),
            ("directory", c.c_wchar_p), ("title", c.c_wchar_p), ("flags", c.c_uint),
            ("offset", c.c_ushort), ("extension", c.c_ushort), ("default_ext", c.c_wchar_p),
            ("data", c.c_void_p), ("hook", c.c_void_p), ("template", c.c_void_p),
            ("reserved", c.c_void_p), ("reserved_size", c.c_uint), ("flags_ex", c.c_uint),
        ]

    buf = c.create_unicode_buffer(suggested, 32768)
    options = OpenFileName(size=c.sizeof(OpenFileName), filter="PCM WAV (*.wav)\0*.wav\0\0",
                           index=1, file=c.cast(buf, c.c_wchar_p), max_file=len(buf),
                           title="另存为新的 WAV 文件" if save else "选择需要处理的 WAV 文件",
                           default_ext="wav", flags=0x80000 | 0x800 | 0x8 | (0 if save else 0x1000))
    dialog = c.WinDLL("comdlg32", winmode=0x800)
    show = dialog.GetSaveFileNameW if save else dialog.GetOpenFileNameW
    if not show(c.byref(options)):
        if dialog.CommDlgExtendedError():
            raise AudioError("audio_dialog_failed")
        raise KeyboardInterrupt
    return Path(buf.value)


def process(source, target, start, duration, channels):
    source, target = source.absolute(), target.absolute()
    if not source.is_file() or source.is_symlink() or source.suffix.lower() != ".wav":
        raise AudioError("audio_pcm_wav_required")
    if source.stat().st_size > MAX_INPUT_BYTES:
        raise AudioError("audio_input_too_large")
    if not target.parent.is_dir() or target.suffix.lower() != ".wav" or os.path.isreserved(target):
        raise AudioError("audio_output_path_invalid")
    if os.path.lexists(target):
        raise AudioError("audio_output_exists")
    fingerprint = digest(source)
    with tempfile.TemporaryDirectory(prefix=".wav-", dir=target.parent) as temp:
        item = dict(path=str(source), mime_type="audio/wav", artifact_id="input", sha256=fingerprint)
        args = dict(filename="result.wav", start_seconds=start, duration_seconds=duration, channels=channels)
        reply = call("audio.prepare", args, {"station/audio": {"input": item, "output_dir": temp}})
        output, = reply["outputs"]
        staged = Path(temp) / "result.wav"
        with wave.open(str(staged), "rb") as audio:
            verified = dict(format="wav", sample_rate=audio.getframerate(), channels=audio.getnchannels(),
                            frames=audio.getnframes(), bits_per_sample=audio.getsampwidth() * 8)
        if verified != output["verification"] or digest(staged) != output["sha256"]:
            raise AudioError("audio_output_verification_failed")
        if digest(source) != fingerprint:
            raise AudioError("audio_input_changed")
        # On Windows rename fails if another writer has already claimed this name.
        if os.name != "nt":
            raise AudioError("windows_required")
        try:
            staged.rename(target)
        except FileExistsError:
            raise AudioError("audio_output_exists") from None
        output.update(path=str(target), name=target.name)
        return reply


def main():
    interactive = len(sys.argv) == 1
    parser = argparse.ArgumentParser(description="裁剪整数 PCM WAV，输出新的 16 位 WAV 文件")
    parser.add_argument("--input", type=Path, required=not interactive)
    parser.add_argument("--output", type=Path, required=not interactive)
    parser.add_argument("--start", type=float, default=0, help="开始秒数")
    parser.add_argument("--duration", type=float, help="裁剪时长（秒），默认到末尾")
    parser.add_argument("--channels", choices=["mono", "preserve"], default="preserve")
    args = parser.parse_args()
    try:
        if interactive:
            print("音频工坊    选择文件后按回车可使用默认值。")
            args.input = select_file(False)
            print("输入文件", args.input)
            args.start = float(input("从第几秒开始 [0]  ").strip() or "0")
            seconds = input("保留多少秒 [到末尾]  ").strip()
            args.duration = float(seconds) if seconds else None
            args.channels = "mono" if input("混合为单声道？输入 y 确认 [保留声道]  ").lower().strip() == "y" else "preserve"
            args.output = select_file(True, args.input.stem + "-剪辑.wav")
        reply = process(args.input, args.output, args.start, args.duration, args.channels)
        if interactive:
            print("已保存", reply["outputs"][0]["path"])
            print("实际时长", reply["coverage"]["actual_duration_seconds"], "秒")
        else:
            print(json.dumps(reply, ensure_ascii=False))
        return 0
    except (EOFError, KeyboardInterrupt):
        print("已取消" if interactive else '{"ok":false,"error":"cancelled"}')
        return 130
    except (ValueError, OSError, wave.Error) as exc:
        code = str(exc) if isinstance(exc, AudioError) else "audio_parameters_invalid" if isinstance(exc, ValueError) else "audio_file_error"
        if interactive:
            print({"audio_output_exists": "输出文件已存在，请换一个文件名。",
                   "audio_range_empty": "开始位置超出音频长度，请调整时间。",
                   "audio_input_too_large": "输入超过 512 MiB，请先分段。"
                   }.get(code, "未生成文件，请检查 PCM WAV 格式、起止时间和目录权限。"), code)
        else:
            print(json.dumps(dict(ok=False, error=code, outputs=[])))
        return 1
    finally:
        if interactive:
            try:
                input("按回车退出。")
            except (EOFError, KeyboardInterrupt):
                pass


if __name__ == "__main__":
    sys.exit(main())
