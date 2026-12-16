"""Windows file chooser for direct, local use only."""
from pathlib import Path


def select_file(save, extension, label, pattern, suggested=""):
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
    options = OpenFileName(size=c.sizeof(OpenFileName), filter=f"{label} ({pattern})\0{pattern}\0\0",
                           index=1, file=c.cast(buf, c.c_wchar_p), max_file=len(buf),
                           title="另存为新文件" if save else "选择需要处理的文件",
                           default_ext=extension, flags=0x80000 | 0x800 | 0x8 | (0 if save else 0x1000))
    dialog = c.WinDLL("comdlg32", winmode=0x800)
    show = dialog.GetSaveFileNameW if save else dialog.GetOpenFileNameW
    if not show(c.byref(options)):
        if dialog.CommDlgExtendedError():
            raise OSError("dialog_failed")
        raise KeyboardInterrupt
    return Path(buf.value)
