# AgentBridge Skills · agentbridge-windows

这是 [AgentBridge 的 AI 助手端 Skills 仓库](https://github.com/870561859/agentbridge-windows)。在运行 AI 助手的 Ubuntu 电脑上安装。使用 Windows 桌面程序的用户请前往 [AgentBridge 主仓库](https://github.com/870561859/AgentBridge)。

**让 Ubuntu 上的 AI 助手连接 Windows 或 Apple 芯片 Mac。** 两端共用一个 Skill，沿用原安装名。助手先核对电脑身份和权限。工作目录可处理文件，完全控制可按授权在 Windows 执行 PowerShell，在 Mac 执行 zsh。

[下载 Skills v1.1.0](https://github.com/870561859/agentbridge-windows/releases/download/v1.1.0/agentbridge-windows-1.1.0.zip) · [安装 Skills](#安装-skill) · [下载 AgentBridge.exe](https://github.com/870561859/AgentBridge/releases) · [Skill 指令](SKILL.md) · [连接协议](references/session.md)

## 用一句话开始

安装完成并交付连接资料后，可以这样对助手说。

> 使用 `$agentbridge-windows` 连接我的 Windows 电脑。先核验主机身份，告诉我当前是哪种控制模式、开放了哪些目录以及各自的读写权限。只检查，不改动。

一次成功的检查可能得到这样的回复。

> 主机指纹匹配，当前为工作目录模式。demo 可以读写，docs 只能读取。没有执行 PowerShell，也没有修改文件。

这里的目录名是示例。你的助手应根据本次 `status` 返回的结果作答。

## 两端分别装什么

| 设备 | 需要准备 |
| --- | --- |
| Windows 电脑 | 运行 [AgentBridge](https://github.com/870561859/AgentBridge)，选择控制模式并启动服务。桌面端内置 SSH 服务 |
| Apple 芯片 Mac | 使用项目所有者提供的 macOS 本地预览包。工作目录支持固定密码。完全控制须在 Mac 上确认并使用独立的本次密码，15 分钟后失效 |
| Ubuntu 助手 | 支持 Skill 的 AI 助手、Python 3、OpenSSH 客户端，以及可安全输入 SSH 密码的终端 |

两台电脑需要在可信内网中互通。连接脚本只使用 Python 标准库和系统 `ssh`、`sftp`，无需安装 pip 包、生成用户密钥或修改 `~/.ssh/config`。

## Windows 大文件和批量传输

Windows 版 1.1.0 起，桌面端默认启用 SFTP。更新 Skill 后，已配对的项目可沿用原凭证。可以这样告诉助手。

> 通过 SFTP 把当前项目的 build/app.zip 传到本地开发机已开放的 demo 目录。先确认读写权限，遇到同名文件先停下，传完核对大小。

助手先用 `status` 确认支持，再使用同一端口、主机指纹和密码。工作目录模式遵守各目录权限。完全控制模式下从 `/C`、`/D` 等本地磁盘选择目标。旧版 Windows 和 Mac 预览版仍按已有 SSH 权限操作。脚本示例见[文件传输](references/session.md#sftp-文件传输)。

## 安装 Skill

以下以 Ubuntu 上的 Codex 为例，使用[用户级技能目录](https://developers.openai.com/codex/skills/)。选一种方式安装即可。

**方式一 · 从仓库安装**

```bash
mkdir -p "$HOME/.agents/skills"
git clone https://github.com/870561859/agentbridge-windows.git \
  "$HOME/.agents/skills/agentbridge-windows"
```

**方式二 · 从发行包安装**

从 [Skills 发布页](https://github.com/870561859/agentbridge-windows/releases) 获取 `agentbridge-windows-版本号.zip`，解压到 `~/.agents/skills/`。如果使用 GitHub 的源码 ZIP，将解压出的 `agentbridge-windows-main` 目录改名为 `agentbridge-windows`。

确认下列文件位于对应位置，避免多套一层文件夹。

```text
~/.agents/skills/agentbridge-windows/
├── SKILL.md
├── agents/openai.yaml
├── references/session.md
└── scripts/
    ├── connect.py
    └── project.py
```

在 Ubuntu 终端检查安装。以下命令只显示版本和帮助，不会连接 Windows。

```bash
cd "$HOME/.agents/skills/agentbridge-windows"
python3 --version
ssh -V
python3 scripts/connect.py --help
python3 scripts/project.py --help
```

在 Codex 中输入 `$agentbridge-windows`。如果没有出现，重启 Codex 后再检查安装路径。其他助手请使用各自支持的 Skill 目录，并确认能调用本地命令和交互式密码输入。

## 首次连接

1. 在 Windows 打开 AgentBridge，保持「工作目录模式」。添加一个项目，先选只读，再点「启动服务」。
2. 点「预览」核对电脑地址、端口和主机指纹。点「仅本次复制」会复制**含真实密码**的连接资料，只通过可信的私密渠道交付。
3. 给助手发送本页开头的只读检查请求。首次连接时，请将助手核验的指纹与 Windows 窗口里的值对照。
4. 核对返回的目录和权限。要改文件，在 Windows 端单独把目标目录改为读写。切换权限后，助手应重新请求 `status`。

**权限由 Windows 端决定。** 即使助手能编辑项目文件，工作目录模式也不能运行测试、执行命令或查看系统事件。完全控制允许使用当前 Windows 帐户运行任意 PowerShell 命令，目录限制暂停，命令不会逐条确认。

## 可以交给助手的任务

| Windows 端授权 | 可以直接发送的请求 |
| --- | --- |
| 工作目录 · 只读 | 阅读 demo 的 README 和依赖清单，列出启动步骤。不要运行项目。 |
| 工作目录 · 读写 | 在 demo 的 README 里补充缺失的环境变量说明。只改这个文件，不填写任何真实密钥。 |
| 完全控制 · 查询 | 查看这台电脑的 CPU、内存和各盘剩余空间。只读查询，不改设置。 |
| 完全控制 · 开发 | 在我指定的 Go 项目里运行单元测试，列出失败用例及原因，先不要修改代码。 |

## 手动验证连接

如果助手没有返回状态，可以在 Ubuntu 的交互终端单独测试。以下命令只查询权限。根据 Windows 端的连接资料逐项填写，`KEY` 只取 `ssh-ed25519` 后面的 Base64 字段，`FP` 保留 `SHA256:` 前缀。

```bash
cd "$HOME/.agents/skills/agentbridge-windows"
read -r -p 'Windows 内网 IPv4 地址 > ' IP
read -r -p '端口，默认 2222 > ' PORT
read -r -p '主机公钥的 Base64 字段 > ' KEY
read -r -p '已从 Windows 端核对的主机指纹 > ' FP
python3 scripts/connect.py "$IP" "${PORT:-2222}" "$KEY" "$FP" status
```

只在 SSH 的密码提示中输入 AgentBridge 专用密码。脚本先比对公钥和指纹，再使用严格的主机校验连接目标。每个请求单独建立一次 SSH 连接。

| 返回内容 | 含义 |
| --- | --- |
| `Mode = workspace` | 可在 `Folders` 列出的目录内操作。`ID` 标识目录，`Writable` 表示能否写入 |
| `Mode = full` | 以 `Commands` 为准，Windows 提供 `powershell`，Mac 提供 `zsh`。此时 `Folders` 为空属于正常情况 |
| `Commands` | 服务端支持的请求类型，具体写权限仍取决于每个目录 |

## 同一个项目，下次直接用

在助手中打开目标项目，通过可信私密会话交付连接卡片。复制和发送都不会直接写入项目，需等助手完成配对。

| 目的 | 如何操作 |
| --- | --- |
| 仅本次使用 | Windows 点「仅本次复制」。Mac 直接复制后附上本次任务。即使当前是固定密码也不会更新配对 |
| 记住 Windows | 直接点「复制并记住到当前项目」。临时密码会切换成固定密码并断开旧连接，已有固定密码直接沿用 |
| 记住 Mac | Mac 选择工作目录和固定密码，复制卡片并附上「请把这台 Mac 记为当前项目的本地开发机」。完全控制的本次密码不能保存 |

**项目级配对仅当前项目可用，其他项目必须单独配对。** 两个按钮写入剪贴板成功后会显示绿色「复制成功」5 秒。首次配对只在目标电脑上查询权限。助手确认成功后，在同一项目的新会话中可以直接说「看看本地开发机开放了哪些目录」。每个项目配对一台本地开发机。要删除配对，说「解除本项目的本地开发机配对」即可。

配对需要 Ubuntu 上可用的 `/usr/bin/systemd-creds --user --with-key=host`、支持 `SSH_ASKPASS_REQUIRE=force` 的 OpenSSH 和首次配对时的隐藏输入终端。配对失败时不会退回明文。临时密码不使用此功能。

本机密文位于 `~/.local/share/agentbridge/projects/`。项目根目录的 `AGENTS.md` 记录内网地址、端口、用户名、主机指纹和使用说明，公开仓库提交前请检查这些信息。在当前项目根目录执行配对命令，脚本会核对工作目录。项目按真实路径和目录身份区分。复制 AGENTS.md 不会带走本机凭证。固定密码本身可用于直接登录，切勿把卡片发往其他项目。移动项目、更换账号或重置密码后请重新配对。共享同一 Ubuntu 帐户的程序也可能使用该帐户的凭据，多租户应使用独立系统帐户。

## 常见问题

**能连接，为什么不能运行测试？**

工作目录只提供受限的文件操作。确实需要运行命令时，由电脑所有者在 Windows 端选择「完全控制」。任务完成后切回工作目录，或直接停止服务。

**密码会保存在哪里？**

`connect.py` 不保存密码。脚本把主机公钥临时写入私有目录，连接结束后清理。固定密码由 Windows 端加密保存。聊天记录、终端录制和平台日志有各自的保留策略，请勿在公共会话中发送连接资料。

**没有输入密码的终端怎么办？**

当前脚本需要交互式终端。请改在能安全输入密码的环境中运行。不要把密码写入命令行、环境变量、脚本、Skill 或仓库。

**多个人能否各自拥有独立权限？**

当前桌面端使用同一个 `agent` 用户和一套当前凭据。连接者共享服务当时开放的权限。不要将同一份连接资料分发给不同信任范围的用户或租户。

**提示身份不匹配、认证失败或写入中断怎么办？**

身份不匹配时停止连接，回到 Windows 端核实设备。认证失败时检查密码是否已轮换。写入中断时先读回文件核实结果，再决定是否重试。

更多文件请求、版本校验和排障细节见[会话判定规则](references/session.md)。反馈问题时请去掉密码、完整连接资料、真实路径和敏感输出。

## 开源许可

本 Skill 的原创代码和文档采用 [0BSD（零条款 BSD）](LICENSE)，可自由使用、修改、商用和再分发，无需署名。
