# sshpass

[![Go 1.22+](https://img.shields.io/badge/Go-1.22%2B-00ADD8.svg)](https://go.dev/)
[![OpenSSH 8.4+](https://img.shields.io/badge/OpenSSH-8.4%2B-brightgreen.svg)](https://www.openssh.org/releasenotes.html)
[![License MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

`sshpass` 是一个用 Go 编写的 SSH 连接管理工具。为常用服务器保存具名配置后，运行 `sshpass`，用上下方向键选择配置并回车即可登录

## 🖥️ 环境与依赖

| 依赖 | 版本或要求 |
| --- | --- |
| 操作系统 | macOS 或 Linux |
| Go | 1.22 或更高版本，用于从源码构建和运行测试。项目仅使用 Go 标准库。 |
| OpenSSH 客户端 | 8.4 或更高版本，运行时需要 `ssh` 位于 `PATH` 中。<br/>8.4 引入了自动传递密码所用的 `SSH_ASKPASS_REQUIRE`。参见 [OpenSSH 发布说明](https://www.openssh.org/releasenotes.html)。 |
| `stty` | 系统自带版本即可，运行时需要位于 `PATH` 中，用于方向键菜单和关闭密码输入回显。 |
| SSH 服务端 | 目标账号需要允许所选认证方式。使用私钥时，服务端需已为该账号授权对应公钥。 |

检查本机依赖。

```sh
go version
ssh -V
command -v stty
```

## 🛠️ 构建与安装

在仓库根目录构建并运行。

```sh
go build -o sshpass .
./sshpass --help
```

如需在任意目录直接运行 `sshpass`，执行 `go install .`，再将安装目录加入 `PATH`。安装目录由 `go env GOBIN` 指定，若该值为空，默认为 `$(go env GOPATH)/bin`。如果系统中已有同名命令，可以用 `command -v sshpass` 检查当前解析到的路径，或在仓库内用 `./sshpass` 显式运行本项目。

## 🚀 使用

```sh
./sshpass add staging
./sshpass
```

新增时依次输入 `Host`、`Port`、`Username`、`Group` 和 `Authentication (password/key)`。端口直接回车使用 `22`，分组直接回车使用 `default`。已有配置未设置分组时也归入 `default`。交互式终端中的密码输入不会回显。

| 命令 | 用途 |
| --- | --- |
| `sshpass` | 打开配置菜单并连接 |
| `sshpass -c NAME/IP [-g GROUP]` | 按名称或 IP 直接连接已保存的配置 |
| `sshpass list` / `sshpass -l` | 列出配置名称和连接地址 |
| `sshpass add NAME` / `sshpass -a NAME` | 创建具名配置 |
| `sshpass edit [NAME]` / `sshpass -e [NAME/IP]` | 编辑配置，省略目标时从菜单选择 |
| `sshpass delete [NAME]` / `sshpass -d [NAME/IP]` | 删除配置，省略目标时从菜单选择并确认，指定目标时直接删除 |
| `sshpass --help` | 查看用法 |

`sshpass -c NAME/IP -g GROUP` 在匹配的分组内查找。省略 `-g` 时，`-c` 按配置文件中的顺序选取第一条匹配项。匹配时优先查找配置名称，再按主机地址查找。不同分组可以使用相同的配置名称。同类候选中，直接连接优先选择分组名完全一致的配置，否则按配置文件顺序选择第一条。

`-g GROUP` 可放在命令前或后，按分组名做不区分大小写的子串匹配。例如，`sshpass -l -g prod` 可列出 `Production` 和 `cn-prod` 的配置。连接菜单、编辑和删除使用相同的筛选规则。新增时，`-g GROUP` 设置分组提示的默认值。

三个菜单均可用 **↑ / ↓** 移动、**Enter** 选择、**q** 退出。按 **/** 开始输入筛选词，可按配置名、分组、主机或用户名实时过滤，匹配不区分大小写。按 **Backspace** 删除最后一个字符，按 **Ctrl+U** 清除筛选并返回完整列表。标准输入来自管道时，可以按提示输入编号。编辑时，直接回车保留该字段的原值。通过菜单删除时输入 `y` 确认，直接回车取消。

### 🔑 登录方式

- **密码**：在认证提示直接回车使用默认的 `password`，然后输入账号密码。连接时程序通过 `SSH_ASKPASS` 向 OpenSSH 提供密码。
- **私钥**：在认证提示输入 `key`，然后填写私钥路径，例如 `~/.ssh/id_ed25519`。配置保存的是文件路径。私钥由 OpenSSH 读取，如果私钥受口令保护，OpenSSH 可以通过已解锁的 `ssh-agent` 使用它，也可以在终端提示输入口令。

已有密码配置可通过 `sshpass edit [NAME]` 切换到私钥认证。此操作会清除原配置中的账号密码。以后切回密码认证时需要重新输入密码。

连接使用 OpenSSH 的默认配置及程序指定的选项，因此 `~/.ssh/config` 中的主机别名和跳板机配置不会应用。OpenSSH 会记录首次连接的主机密钥，并在已记录的密钥发生变化时拒绝连接。

## ⚙️ 配置与迁移

| 路径 | 用途 |
| --- | --- |
| `~/.sshpass/profiles.json` | 保存配置、私钥路径或使用 AES-256-GCM 加密后的密码 |
| `~/.sshpass/key` | 有密码需要保存时随机生成的本地加密密钥 |
| `~/.sshpass/profiles.lock` | 串行化配置写入 |

配置文件和密钥文件的权限均为 `0600`。同时取得这两个文件的人可以解密密码。备份时应限制访问权限，密钥丢失后无法恢复原密码。

## 🧪 开发与验证

- [main.go](main.go) 处理命令、配置增删改和 OpenSSH 调用。
- [terminal.go](terminal.go) 管理终端模式和交互选择菜单。
- [storage.go](storage.go) 负责配置读写、加密和旧配置迁移。
- [smoke_test.go](smoke_test.go) 覆盖配置生命周期、用户名保存、加密迁移和 OpenSSH 调用参数。

```sh
go test ./...
go vet ./...
```

测试使用临时配置和模拟的 SSH 客户端，无需访问真实服务器。

## 📄 许可证

本项目采用 [MIT 许可证](LICENSE)。
