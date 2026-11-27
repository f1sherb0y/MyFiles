<p align="center">
  <img src="docs/images/logo.png" width="112" alt="MyFiles">
</p>

<h1 align="center">MyFiles</h1>

<p align="center">
  <a href="https://github.com/f1sherb0y/MyFiles/releases/latest/download/MyFiles-setup-amd64.exe"><b>下载安装包（最新版，Windows 10 / 11，64 位）</b></a>
  ·
  <a href="https://github.com/f1sherb0y/MyFiles/releases/latest/download/MyFiles-portable-amd64.exe">免安装版</a>
  ·
  <a href="https://github.com/f1sherb0y/MyFiles/releases/latest">所有版本</a>
</p>

一个快、紧凑的文件管理器，Windows 和 Linux 上都能用，用来替代资源管理器（或 Thunar、Nautilus）。界面用 [MyGo](https://github.com/egoist/mygo) 的原生 UI 在 GPU 上画，纯 Go，没有 cgo，单个 19 MB 的 exe。

**浏览和切换视图**

![进文件夹、切换视图、点地址栏回到上级](docs/images/browse.gif)

**分屏和设置标签页**

![向右、向下分屏，各看各的文件夹；设置是一个标签页](docs/images/split.gif)

**输入地址**

![地址栏变成输入框，输入路径](docs/images/address.gif)

- **快**：进一个文件夹，从发出导航到画面交给显示，本地磁盘上是 3–7 ms（5,000 项的 System32 约 6 ms，26,000 项的 WinSxS 约 25 ms）。同一台机器上 Explorer++ 是 53 ms–14.8 s，最小差距 16 倍；测法和完整数字见 [docs/benchmark.md](docs/benchmark.md)。文件夹的第一帧尽量就是最终的画面：见过的类型的图标和类型名直接在，没见过的最多等 10 ms，不会先排错列数再跳一下。
- **搜索**：在文件夹里直接打字（或点放大镜）就搜这个文件夹（含所有子文件夹），Ctrl+Shift+F 或点电脑图标搜整台电脑，这时应用和系统设置也在结果里。236 万个文件的盘上一次搜索 3–5 ms；支持模糊匹配、拼音、繁简互通、`!` 排除、`^` `$`、路径、类型和大小时间筛选、自定义类型，`cs 词` 搜文件内容（PDF、Office、文本），结果里可以直接重命名。语法和排序对齐 [Lertaro](https://github.com/Lertaro/Lertaro)，在它自己的测试数据上同机快 2–10 倍。NTFS 盘建索引后用变更日志实时跟进，其他盘用目录变更通知，都不装系统服务。索引是映射的文件，不占程序自己的内存：1700 万个文件的五个盘，程序的私有内存不到 70 MB。见 [docs/design.md](docs/design.md#搜索)。
- **标签 + 分屏**：把标签拖到窗格的上、下、左、右边缘就分屏，拖到别的窗格就并过去，像窗口贴靠。
- **终端**：Ctrl+` 在当前文件夹的下半部分打开一个终端（PowerShell），目录就是当前文件夹；再按在文件和终端之间来回切。终端是标签页，可以拖动、分屏，用的是 [Ghostty](https://ghostty.org) 的模拟器，随程序自带，不联网也能用。
- **地址栏**：每一级路径是一个按钮；点空白处或按 Ctrl+L 变成输入框，可以输入、复制、粘贴。
- **文件操作**：标签之间、窗格之间、和别的程序之间拖放；Ctrl+C / X / V 和资源管理器互通。
- **默认打开方式**：选择应用时勾选「设为系统默认打开方式」，同时更新 Windows 的文件关联，在资源管理器里打开同类文件也会使用所选应用。支持 Windows 10 和 Windows 11。
- **多种视图**：详细信息、列表、平铺、中 / 大 / 超大图标；图标视图里图片和视频显示缩略图。
- **侧栏**：固定的文件夹（首次从资源管理器的快速访问导入）、最近用过的文件夹，以及此电脑、网络、WSL 发行版的可展开树。
- **不占着文件夹**：标签开在一个文件夹里，不妨碍别的程序改它上级文件夹的名、移动或删除它；文件夹被改名，标签跟着走。
- **回收站**：在标签里打开，可以排序、筛选、还原、永久删除、清空。
- **多语言**：英文和简体中文，默认跟随系统语言，也可以在设置里指定。
- **自动更新**：后台检查 GitHub 上的新版本并下载，好了之后左上角出现「重启以更新」。
- **安静**：没有导航的咔哒声，没有按键的叮声。
- **可以设成默认文件管理器**，也可以随时还原。

## 安装

### Linux

从 [Releases](https://github.com/f1sherb0y/MyFiles/releases/latest) 取 `.deb`、`.rpm`，或者 `install.sh` 加 `myfiles-<版本>-linux-amd64.tar.gz`（`sh install.sh myfiles-…tar.gz`，装到 `~/.local/myfiles.app`，命令是 `~/.local/bin/myfiles`，不需要 root；`sh install.sh --uninstall` 卸载）。自己构建见下面。运行时只需要 GTK 3（桌面上本来就有），没有 cgo。Linux 上各项功能怎么对应到桌面的规范，见 [docs/design.md](docs/design.md#linux)。

### Windows

下载 [MyFiles-setup-amd64.exe](https://github.com/f1sherb0y/MyFiles/releases/latest/download/MyFiles-setup-amd64.exe)（总是最新版）运行即可，只装给当前用户，不需要管理员权限；[MyFiles-portable-amd64.exe](https://github.com/f1sherb0y/MyFiles/releases/latest/download/MyFiles-portable-amd64.exe) 是免安装的单个文件。带版本号的文件和旧版本在 [Releases](https://github.com/f1sherb0y/MyFiles/releases/latest) 页。安装包没有代码签名，Windows 可能会提示「未知发布者」。

## 构建和运行

需要 Go 1.27。

```powershell
.\tools\setup-mygo.ps1      # 只需一次：取 MyGo 并打上 patches\mygo.patch，取终端的模拟器库
.\build.ps1                 # 生成 bin\myfiles.exe
.\bin\myfiles.exe D:\Code     # 打开一个文件夹
go test ./internal/...      # 测试（不弹窗口，不出声）
```

Linux：

```sh
./tools/setup-mygo.sh       # 只需一次，同上
./build.sh                  # 生成 bin/myfiles 和 bin/dist/linux-amd64 下的 deb / rpm / tar.gz / install.sh
./build.sh install          # 构建并装到 ~/.local
go test ./internal/...
```

## 命令行

```
myfiles [选项] [路径...]

  每个路径开一个标签；路径是文件就打开它所在的文件夹并选中它。
  不带路径启动时恢复上次的标签和分屏。

  -n, --new-window         开新窗口，而不是在已运行的窗口里加标签
      --select <路径>      打开所在文件夹并选中
      --split <right|down> 第二个路径起放到旁边的窗格
      --set-default        设为默认文件管理器
      --unset-default      还原
  -h, --help   -v, --version
```

explorer.exe 的参数也认，所以别的程序按资源管理器的方式调用也行：

```
myfiles /select,D:\dir\file.txt
myfiles /e,/root,D:\dir
myfiles /n,D:\dir
myfiles shell:Downloads
myfiles file:///D:/dir
```

Linux 上路径之外还认 `file:///…`、`trash:///`、`computer:///`、`~/…`、`$HOME/…`。

MyFiles 是单实例的：再次启动只是把参数交给正在运行的那个。

## 快捷键

| | |
|---|---|
| Ctrl+T / Ctrl+W / Ctrl+Shift+T | 新标签 / 关标签 / 重新打开刚关的 |
| Ctrl+Tab、Ctrl+1…9 | 切换标签 |
| Ctrl+\ / Ctrl+Shift+\ | 向右 / 向下分屏 |
| F6 | 切换窗格 |
| Ctrl+` | 在当前文件夹下方打开终端；在文件夹和它的终端之间切换 |
| Ctrl+Shift+` | 再开一个终端 |
| Alt+← / Alt+→ / Alt+↑、Backspace | 后退 / 前进 / 上一级 |
| Ctrl+L、Alt+D、F4 | 编辑地址 |
| 直接打字、Ctrl+F、F3 | 在当前文件夹（含子文件夹）里搜索 |
| Ctrl+Shift+F | 搜索整台电脑 |
| Esc | 结束搜索，回到文件夹 |
| Ctrl+Shift+1…6、Ctrl+滚轮 | 详细信息 / 列表 / 平铺 / 中 / 大 / 超大图标 |
| Ctrl+C / X / V、Delete、Shift+Delete、F2 | 复制 / 剪切 / 粘贴、删除、永久删除、重命名 |
| Ctrl+Shift+N | 新建文件夹 |
| Ctrl+Shift+C | 复制路径 |
| Ctrl+H | 显示 / 隐藏隐藏文件 |
| Ctrl+B | 侧栏 |
| Ctrl+, | 设置 |
| Ctrl+N | 新窗口 |
| Alt+Enter | 属性 |

鼠标：中键点文件夹路径的某一级、侧栏的位置，在新标签里打开；中键点标签关闭它；右键菜单的「More」子菜单里是系统和别的程序加的项（7‑Zip 之类的扩展），由 MyFiles 自己画；最后的「System Menu…」打开系统原生的右键菜单。

## 设为默认

设置（Ctrl+,）里有两个开关：「用 MyFiles 打开文件夹」和「Win+E 打开 MyFiles」。只改当前用户的注册表，不需要管理员权限；关掉时把原来的值原样写回。细节见 [docs/design.md](docs/design.md#默认文件管理器)。

Linux 上是「用 MyFiles 打开文件夹」（`inode/directory` 的默认程序）和「别的程序“在文件夹中显示”时用 MyFiles」（`org.freedesktop.FileManager1`，Xfce 上还有首选文件管理器）；只写当前用户的配置，关掉时还原。安装本身不改默认。Xfce 上 Super+E 这类写死了 `thunar` 的快捷键也一并改成 MyFiles。设置里还有「在后台保持就绪」：关掉最后一个窗口后进程留着、登录时自动启动，再开窗口就不用等启动（`myfiles --quit` 结束它）。

## 范围之外

- 控制面板这类不是目录的位置：遇到就交给资源管理器（回收站除外，它在 MyFiles 里打开）。
- 别的程序调用「在文件夹中显示并选中」（`SHOpenFolderAndSelectItems`）时，系统直接找资源管理器的窗口，不经过文件夹关联，所以仍然是资源管理器。
- Linux 上没有的：系统原生的右键菜单和属性页（桌面没有可以调用的；属性是 MyFiles 自己的对话框，右键菜单里有 Thunar 的自定义动作和 Nautilus 的脚本）、列出一台机器的共享（已经挂载的网络位置能看）、读 NTFS 的 MFT（见设计文档）。
- macOS：代码按平台分好了层，能编译，但 `shell` 包在 macOS 上还是桩。

## 文档

- [docs/design.md](docs/design.md)：分层、为什么快、从 Explorer++ 学了什么、MyGo 的补丁。
- [docs/benchmark.md](docs/benchmark.md)：实测数字和测法。
