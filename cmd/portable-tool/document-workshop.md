# 文档工坊 · Windows x64 独立版

解压后双击 **Tool.exe**，选择一个本地文件。

- 打开 Word 的 DOCX 可以逐段阅读，预览后输入字号可调整首个使用「标题」或「标题 1」样式的主标题。输入 8 至 48 磅之间的整数或半磅数值，例如 `16.5`。另选新文件名保存。
- 打开 Excel 的 XLSX 可以阅读已保存的内容。公式使用文件中的缓存结果，不重新计算。
- 打开 UTF-8 文本可以输入标题，并将各行写成可编辑的 Word 段落。输出文件须为新的 DOCX。

移动时保留整个 `document-workshop` 文件夹。可单独运行，也可放入工作站的 `publictools` 目录。随包自带解释器。基础版只含上述功能。带 PDF 的版本可在选择文件时看到 PDF 选项。文档内容来自输入文件，请自行判断其中的信息。

## 带 PDF 的版本

- 选择 DOCX，预览结束后输入 `P`，另选新文件名导出 PDF。支持正文、标题、简单表格及部分嵌入图片。保存前会回读 PDF 并比对归一化的文字。请自行检查分页、字体、图片和表格位置。复杂排版可能无法转换。
- 选择 PDF，回车可从指定页阅读，输入 `T` 可选页并另存为 UTF-8 文本。只处理已有的文字层。没有可提取文字的页会单独标出。扫描件请按下方 OCR 步骤处理。加密 PDF 请先提供已解密的副本。
- 在 PowerShell 中也可以使用以下命令。页码从 1 开始，未填页数时读到末页。`next_page` 给出下一组页码，`next_text_offset` 用于继续读取同一组页面。

```powershell
.\Tool.exe export-pdf --input "记录.docx" --output "打印版.pdf"
.\Tool.exe inspect --input "打印版.pdf" --start-page 1 --page-limit 2 --limit 2000
.\Tool.exe extract-text --input "打印版.pdf" --output "提取内容.txt"
.\Tool.exe verify --input "打印版.pdf" --expect "会议记录"
```

PDF 版使用随包的离线 ReportLab、pypdf、charset_normalizer 和 Noto Sans SC，许可文件位于 `runtime/pdf` 的各组件目录。工作站受管接口仍按宿主授权和运行环境提供功能。

## 带离线 OCR 的版本

1. 双击 **Tool.exe**，选择 PNG、JPEG 或 BMP 图片。扫描 PDF 请选择文件后输入 `R`，填起始页和页数。直接回车使用默认值，从第 1 页读到末页。
2. 输入 `S` 并选择新的 TXT 文件名，或直接回车仅预览。程序在本机识别简体中文和英文。已有同名文件不会被覆盖。
3. 对照原件检查姓名、金额和日期。文件回读只能检查文字是否保存完整，识别仍可能有误。若处理中断，已完成的页面会显示在窗口中，程序提示下一页，且不保存残缺的 TXT。要分别保存，可重新指定各段的起始页和页数。

```powershell
.\Tool.exe ocr --input "截图.png" --layout
.\Tool.exe ocr --input "扫描件.pdf" --start-page 2 --page-limit 3 --output "第2到4页.txt"
```

命令行默认 `--language chi_sim+eng`，可选 `chi_sim`、`eng`、`eng+chi_sim`。`--layout` 附带识别位置和置信度。`--psm` 可选 3 至 11 或 13，默认 6，按单个文本块处理。`--timeout` 默认为每页每个处理步骤 90 秒。PDF 使用 `--dpi 200`，可选 96 至 300。渲染单页超过 8000 像素边长或 1600 万像素时，可降低 DPI 再试。分批读取请使用 `evidence.next_page`。若 `partial` 为 true，请检查 `error` 并从提示页重试。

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
