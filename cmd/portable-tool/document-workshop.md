# 文档工坊 · Windows x64 基础包

解压后双击 **Tool.exe**，选择一个本地文件。

- 打开 Word 的 DOCX 可以逐段阅读，预览后输入字号可调整首个使用「标题」或「标题 1」样式的主标题。输入 8 至 48 磅之间的整数或半磅数值，例如 `16.5`。另选新文件名保存。
- 打开 Excel 的 XLSX 可以阅读已保存的内容。公式使用文件中的缓存结果，不重新计算。
- 打开 UTF-8 文本可以输入标题，并将各行写成可编辑的 Word 段落。输出文件须为新的 DOCX。

移动时保留整个 `document-workshop` 文件夹。可单独运行，也可放入工作站的 `publictools` 目录。基础包自带解释器。PDF 转换、OCR 和页面渲染另需相应环境，本包未附带。文档内容来自输入文件，请自行判断其中的信息。

## 命令行

在工具目录中打开 PowerShell。读取结果的 `text_eof` 为 false 时，将 `next_text_offset` 用作下一次的 `--offset`。

```powershell
.\Tool.exe inspect --input "文档.docx" --offset 0 --limit 2000 --layout
.\Tool.exe inspect --input "明细.xlsx"
.\Tool.exe create --input "正文.txt" --title "会议记录" --output "记录.docx"
.\Tool.exe revise-title --input "记录.docx" --size 16.5 --output "记录新版.docx"
.\Tool.exe verify --input "记录新版.docx" --expect "会议记录"
```

`create` 也支持用文档工坊的 JSON 布局作为输入。基础校验检查内容和摘要，版面需另行检查。

## 受管接口参考
