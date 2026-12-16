# 维护项目主页与手册

[项目主页](https://roamerfly.github.io/Agent-home-station/) 由 [site](../site/) 和 [构建脚本](../scripts/build_project_site.py) 生成。角色图复用工作站的 WebP。下载目录取自 [README](../README.md) 的发布链接。更新版本时同步检查平台、批次、组件数量和链接，勿把本地文件写入网址。

手册源文件保留在本目录。网站的手册入口是 `handbook.html`，其余六个章节沿用原有的文件名。新增章节时更新 [章节清单](../scripts/build_handbook.py) 及手册目录。

## 本地预览

在仓库根目录执行，使用独立 Python 环境。输出目录仅用于生成站点。

~~~powershell
python -m pip install Markdown==3.8.2
python scripts/build_project_site.py
python -m http.server 8000 --bind 127.0.0.1 --directory dist/pages
~~~

打开 http://127.0.0.1:8000/ 检查下载分类、安装指南、手册章节和首页返回链接。

## 发布

GitHub Pages 的发布源选择 GitHub Actions。[发布工作流](../.github/workflows/pages.yml) 在 main 的网站相关文件变化后自动构建，仅上传 `dist/pages`。可在 Actions 的 Project pages 中手动运行 main。无需向源码分支提交生成的 HTML。

若单独维护 Wiki，执行 `python scripts/build_handbook.py wiki temp/handbook-wiki`，审阅后在 Wiki 仓库单独提交。网站工作流不会改动 Wiki。
