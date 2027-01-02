<p align="center">
  <img src=".github/kerynex.svg" width="88" height="88" alt="Kerynex">
</p>

<h1 align="center">Kerynex CLI</h1>

<p align="center">在终端里登录、收发消息，按服务环境切换账号。可以把本地测试和远程服务的会话分开保存。</p>

<p align="center">简体中文 · <a href="README.en.md">English</a></p>

[快速开始](#快速开始) · [连接服务](#连接服务) · [源码导览](#源码导览) · [贡献指南](CONTRIBUTING.md)

## 快速开始

**开发环境** · Go 1.26.2+

依赖版本由 `go.mod` 指定。跨仓库开发时，将依赖仓库放在同级目录，在当前仓库创建本地工作区。已有工作区只需执行对应的 `go work edit` 命令。工作区文件不提交。

```sh
go work init .
go work edit -replace=github.com/kerynex/kerynex-proto=../kerynex-proto
```

在当前仓库执行以下命令。

```sh
mkdir -p bin
go build -o bin/kerynex-cli .
./bin/kerynex-cli --help
go test ./...
```

看到帮助页即表示客户端可以启动。登录和收发消息需要可访问的服务端与网关。

在会话中使用 `/thread 104` 打开消息 104 所属的话题。直接输入默认回复根消息，使用 `/reply 102 内容` 精确回复一条已加载的消息，也可输入 `/reply 102 /file ./notes.txt`。PgUp 加载更早的回复，`/back` 返回主时间线。进入会话会读到当时的末尾，单独浏览话题不会改变已读。需要支持话题的服务端。

## 隐私、举报与账号注销

使用支持 `SafetyService` 的服务端，登录后按 **Ctrl+G** 打开隐私面板。在面板内用 `report MSG abuse` 举报他人消息，`support 内容` 提交私密工单或申诉，`cases` 查询回复。运营人员可核查被举报的内容。请勿提交凭据。

用 `share MSG AGENT` 授权自己发出的一条消息。末尾追加 `file` 允许下载附件与缩略图。核对接收方后输入 `SHARE` 确认。授权一小时，使用 `grants` 查看、`revoke ID` 撤销。外部运营方可能保留副本，已签发的链接可能仍有效。用 `delete-account` 并输入专用验证码确认永久注销，所有设备将退出登录。收到注销成功确认后，CLI 将退出并清除此服务器下该账号的本地缓存。如其他实例仍在运行，关闭后按提示执行 `cache clear` 并指定账号编号。注销后将排队清理本人消息和上传文件，其他设备、外部副本与备份可能保留数据。[私密求助与账号注销](https://kerynex.codectn.com/zh-CN/help) · [默认服务隐私政策](https://kerynex.codectn.com/zh-CN/docs/service)。

## 连接服务

首次运行默认连接 `https://kerynex.codectn.com`。使用 `./bin/kerynex-cli --login` 打开登录界面。可使用邮箱和密码登录。服务开启邮件验证后，也可用邮箱验证码注册、登录或找回密码。已保存的环境优先。下面演示如何额外保存一个名为 `local` 的环境，并只在本次启动时选择它。

```sh
./bin/kerynex-cli env create local --server http://localhost:8080
./bin/kerynex-cli env list
./bin/kerynex-cli --env local --login
```

环境只需创建一次。使用 `env use local` 持久切换，使用 `account list` 查看已登记的本地账号。远程服务请使用 HTTPS 地址。

以下命令在 `bin/kerynex-cli` 后使用。

| 操作 | 命令或参数 |
| --- | --- |
| 查看指定环境的账号 | `--env local account list` |
| 仅本次使用指定账号 | `--account <identity>` |
| 跳过自动登录 | `--login` |

已有登录会话时，如果启动时服务暂不可用，客户端会自动重试获取连接地址。服务恢复后会重新连接并同步离线期间的消息。

## 无交互收发

默认只读当前账号的登录凭据。可在子命令后指定 `--account user_123`。命令不会轮换刷新令牌，登录过期后请在终端界面重新登录。自动化环境也可同时注入 `KERYNEX_SERVER` 和 `KERYNEX_TOKEN`，不能与账号或配置参数混用。远端使用 HTTPS，凭据不要写在命令行中。

```sh
bin/kerynex-cli message cursor
printf '%s' 'hello' | bin/kerynex-cli message send --conversation 42 --client-id 701
bin/kerynex-cli message get --conversation 42 --id 101
bin/kerynex-cli message history --conversation 42 --limit 20 --before 101
printf '%s' 'reply' | bin/kerynex-cli message send --conversation 42 --reply-to 101
bin/kerynex-cli message history --conversation 42 --thread 101 --after 0
bin/kerynex-cli message watch --conversation 42 --sn 120
```

用 `message source --conversation 42 --id 102` 按回复编号重新读取直接来源。话题根由 `thread_root_id` 标识，直接父消息由 `reply_to.message_id` 标识。引用预览不代表当前有权读取原文。来源不可见时命令失败，标准输出为空。

在用户会话中，先核对自己的原消息、接收方和附件，再按需运行以下命令。编号均为示例。授权一小时，普通消息省略 `--include-attachment`。撤销需要授权列表中的 `grant_id`，不能收回已有的下载链接和副本。

```sh
bin/kerynex-cli message grant --conversation 42 --id 101 --agent 27 --confirm --include-attachment
bin/kerynex-cli message grants --conversation 42 --id 101
bin/kerynex-cli message revoke --conversation 42 --id 101 --grant 88
```

示例中的编号请替换为实际值。发送默认保留标准输入中的换行，`--json` 接受协议的 `MessageBody`，附件需先上传并提供文件编号。每次新发送使用不同的 `--client-id`，仅在服务端去重期限内重试同一条消息时复用。历史分页向前用最小消息编号作为 `--before`，向后用最大编号作为 `--after`。

单次命令输出 JSON，64 位编号采用十进制字符串。失败以非零状态退出，诊断写入标准错误。用户会话可用 `message cursor` 获取当前 `sn`，再用 `watch` 每秒轮询增量，临时故障自动退避。`--once` 读完积压页后退出。每行 JSON 含 `sn`，消息行另含 `message_envelope`。只有 `sn` 的行表示已跳过无关更新。处理成功后按服务、账号及筛选条件保存最后的 `sn`，下次从该值继续。游标过期时先取新游标，再重读历史并按消息编号与版本合并。Agent 令牌只支持获准的消息操作，实时接收请使用 [Go Agent 示例](https://github.com/kerynex/kerynex-x/tree/main/examples/scoped-agent)。

## 消息整理与跨设备同步

```sh
bin/kerynex-cli workspace find --chat 42 --view mentions --sender 7
bin/kerynex-cli workspace mark --chat 42 --id 101 --kind saved
bin/kerynex-cli workspace forward --chat 42 --to 88 --ids 101,102 --batch 8001 --merge
bin/kerynex-cli workspace state --chat 42
printf '%s' 'draft' | bin/kerynex-cli workspace state --chat 42 --anchor 101 --save --version 0
printf '%s' 'build,review' | bin/kerynex-cli workspace settings --keywords
bin/kerynex-cli workspace presence --user 7
```

`find` 支持 `saved / pin / later / mentions / inbox / threads / media / image / video / audio / file`。用毫秒时间戳 `--from` 和 `--until` 指定左闭右开区间。单会话用返回的非零 `next_before_id` 作为 `--before` 继续。跨会话检索限最近 12 个会话，每个最多扫描 100 条。个人标记用 `--remove` 取消。通知中心跳过免打扰会话，`message send --mention ID` 添加真实提及。

转发最多选同一会话的 20 条文本或 Markdown，输出纯文本。省略 `--merge` 逐条发送。为每批预留 20 个连续客户端编号，重试同一批时复用参数。草稿仅同步纯文本，先读取版本，提交空输入清空。话题加 `--thread`。在线状态默认关闭，`workspace settings --share-presence` 仅向双向联系人开启，传 `--share-presence=false` 关闭。

群主用 `workspace admin --group ID --user ID` 设置管理员。群主或管理员用 `workspace invite --group ID` 生成 24 小时邀请链接，追加 `--remove` 撤销。请妥善保管链接，仅通过标准输入传给 `workspace join`，避免写入命令历史。

## 输入状态与回执

客户端和服务端均使用 v0.4.0 或更高版本时，TUI 只在编辑时分享输入状态。私聊单勾表示对端设备确认收到，双勾表示对方确认了会话位置。群聊显示人数，输入 `/readers 104` 查看名单，输入 `/readers 104 800` 从用户 ID 800 之后继续。

脚本默认不报告真人输入和已读。收到并保存一条私聊消息后可显式确认送达。仅在前台打开时确认会话位置。使用独立的登录设备订阅在线事件，重连后重新查询回执。

```sh
kerynex-cli activity confirm --chat 8589934593 --ids 10
kerynex-cli activity confirm --chat 8589934593 --through 10
kerynex-cli activity receipts --chat 42 --ids 104 --readers 104
kerynex-cli activity settings --typing=false --read=false
kerynex-cli activity watch --chat 42 --device "$KERYNEX_DEVICE"
```

## 跟踪 Agent 任务

使用桌面端显示的任务号和轮次。以下示例从第 3 版之后继续读取。将最后处理的 `version` 和任务号一起保存。请妥善保管 JSON 输出，其中可能包含草稿。

```sh
bin/kerynex-cli task get --id 42 --run 1
bin/kerynex-cli task watch --id 42 --run 1 --after 3
bin/kerynex-cli task result --id 42 --run 1
```

用 `task cancel --id 42 --run 1 --version 3` 停止已核对版本。冲突时返回当前状态并以非零码退出。CLI 不批准任务。

## 邮箱登录与附件

服务开启邮箱验证码后，在登录界面选择验证码并输入邮箱收到的六位数字。使用 `/media 本地文件路径` 发送图片、音频或视频，使用 `/md 内容` 发送 Markdown。终端显示媒体摘要与下载命令。需要保留原文件名时使用 `/file`。聊天输入框支持 `/file 本地文件路径` 和 `/download 文件ID`。文件路径可包含空格。下载时会创建新文件，实际保存路径显示在状态栏。单文件上限 100 MiB。上传方式由服务端指定。

下载遇到连接中断、限流或临时网关故障时，客户端会使用原链接从头重试，最多再试 3 次。只有在首分钟内、签名有效期还剩两秒以上时才会发起重试。若链接已过期，请重新运行 `/download 文件ID`。大文件重试会再次消耗流量。

上传遇到 429 时自动退避。若签名要求禁止覆盖，连接中断、408、502、503 或 504 也可触发最多 3 次重试。每次都使用原链接从头上传，所有重试合计最多 8 次，仅在首分钟且签名还剩两秒以上时发起。存储报告冲突时不会自动确认或发送消息。

## 登录设备

在会话列表按 `p` 进入个人资料，再按 `d` 查看登录设备。用 `j`、`k` 选择其他设备，按 `x` 后用 `y` 确认移除，或按 `n` 取消。`r` 刷新列表，`Esc` 返回。

## 本地数据

默认配置位于 `~/.kerynex/config.yaml`，可通过 `--config` 指定其他文件。账号数据保存在 `~/.kerynex/servers/<scope>/accounts/user_<id>/`。目录按环境名、服务地址和用户编号隔离。排查问题时先核对活动环境和服务地址，请勿上传整个数据目录。

退出登录会移除本机的会话凭据。已缓存的消息、下载文件和账号信息可能继续保留。要清理本地数据，请先关闭同一环境和服务地址下的所有 CLI 窗口，再运行 `kerynex-cli cache list` 核对账号。请先备份需要保留的下载文件。

- `kerynex-cli cache clear user_123` 仅清理指定账号。请将示例替换为列表中的账号标识。省略标识时只清理当前账号，不会自动改选其他账号。
- `kerynex-cli cache clear --all` 清理该环境和服务地址下的所有账号及日志。仅需删除日志时使用 `kerynex-cli log clear`。

清理不会注销服务端账号、撤销其他设备、删除服务器消息或清除另存到其他目录的文件。需撤销设备时请先在登录设备列表中操作。

卸载前先退出登录。如需清理本地数据，请先备份下载内容，再用上面的命令清理。通过 PowerShell 的 `Get-Command kerynex-cli` 或 POSIX 终端的 `command -v kerynex-cli` 确认位置，只移除自己安装的可执行文件。若使用包管理器安装，请通过相同工具卸载。

## 源码导览

| 路径 | 用途 |
| --- | --- |
| [`cmd/`](cmd/) | 环境、账号、缓存和日志命令 |
| [`internal/ui/`](internal/ui/) | 终端视图和交互 |
| [`internal/config/`](internal/config/) | 环境与账号配置 |
| [`internal/service/`](internal/service/) | 登录、消息与同步逻辑 |

## 版本发布

维护者推送新的稳定标签 `vMAJOR.MINOR.PATCH` 后，[工作流](.github/workflows/verify.yml)会在检查通过后创建 [GitHub Release](https://github.com/kerynex/kerynex-cli/releases)。发布 macOS、Linux 和 Windows 的 x86_64 与 ARM64 压缩包。官网安装脚本和 `kerynex-cli update` 使用同一份 `cli.json` 清单。

下载后可对照 `SHA256SUMS` 检查文件，或用下面的命令验证构建来源。

```sh
gh attestation verify ./FILE --repo kerynex/kerynex-cli
```

## 参与项目

[贡献指南](CONTRIBUTING.md) · [行为准则](CODE_OF_CONDUCT.md) · [安全报告](SECURITY.md)

## 许可证

项目源码和文档采用 [Mozilla Public License 2.0](LICENSE)（MPL-2.0）。第三方组件遵循各自的许可证。

许可证不授予 Kerynex 名称或标志的商标权。发布衍生版本时，请清楚标明发布者，避免暗示获得官方认可。

运行 `python3 scripts/package.py dist` 可在新目录生成六个平台与架构组合的候选包。每个包都包含对应的 `THIRD_PARTY_NOTICES.txt`。安装后可使用 `kerynex-cli licenses` 离线查看同一份声明。直接使用 `go build` 构建的开发版本不含此清单。

发布打包使用 `GOWORK=off` 和锁定的模块版本。[独立的 Windows 资源生成器](scripts/winres/)将产品名称和版本写入两种 Windows 可执行文件。每段版本号范围为 0 至 65535。文件版本信息不具备 Authenticode 签名的作用。

## 个人跟进

`workspace follow create --chat 42 --id 101 --due 2030-06-10T09:30:00+08:00` 创建个人提醒。脚本为每个操作设置独立的 `--request UUID`，断线重试复用原值及全部参数。使用 `workspace follow list --view inbox` 查看提醒，按返回的 `next_before_id` 传入 `--before`，直至游标为空。改期、完成、重开、删除和委托均需提供来源及列表中的 `--version`，改期传 `--due none` 清除时间。

委托前核对已有授权，使用 `workspace follow delegate --chat 42 --id 101 --version 3 --grant 9 --confirm`。Android 批准并执行后用 `task get --id 9` 核对内容和版本。仅当确定要以本人身份公开给会话成员时，才执行 `workspace publish --chat 42 --id 101 --version 4 --task 9 --task-version 6 --confirm`。以上编号仅为示例。
