# sshpass

`sshpass` 是一个用 Go 编写的 SSH 连接管理工具。为常用服务器保存具名配置后，运行 `sshpass`，用上下方向键选择配置并回车即可登录。命令行提示使用英文。

## 环境与依赖

| 依赖 | 版本或要求 |
| --- | --- |
| 操作系统 | macOS 或 Linux |
| Go | 1.22 或更高版本，用于从源码构建和运行测试。项目仅使用 Go 标准库。 |
| OpenSSH 客户端 | 8.4 或更高版本，运行时需要 `ssh` 位于 `PATH` 中。8.4 引入了自动传递密码所用的 `SSH_ASKPASS_REQUIRE`。参见 [OpenSSH 发布说明](https://www.openssh.org/releasenotes.html)。 |
| `stty` | 系统自带版本即可，运行时需要位于 `PATH` 中，用于方向键菜单和关闭密码输入回显。 |
| SSH 服务端 | 目标账号需要允许 SSH 密码认证。 |

检查本机依赖。

```sh
go version
ssh -V
command -v stty
```

## 构建与安装

在仓库根目录构建并运行。

```sh
go build -o sshpass .
./sshpass --help
```

如需在任意目录直接运行 `sshpass`，执行 `go install .`，再将安装目录加入 `PATH`。安装目录由 `go env GOBIN` 指定，若该值为空，默认为 `$(go env GOPATH)/bin`。如果系统中已有同名命令，可以用 `command -v sshpass` 检查当前解析到的路径，或在仓库内用 `./sshpass` 显式运行本项目。

## 使用

```sh
./sshpass add staging
./sshpass
```

新增时依次输入 `Host`、`Port`、`Username` 和 `Password`。端口直接回车使用默认值 `22`，交互式终端中的密码输入不会回显。

| 命令 | 用途 |
| --- | --- |
| `sshpass` | 打开配置菜单并连接 |
| `sshpass list` | 列出配置名称和连接地址 |
| `sshpass add NAME` | 创建具名配置 |
| `sshpass edit [NAME]` | 编辑配置，省略名称时从菜单选择 |
| `sshpass delete [NAME]` | 删除配置，省略名称时从菜单选择并确认，指定名称时直接删除 |
| `sshpass --help` | 查看用法 |

三个菜单均可用 **↑ / ↓** 移动、**Enter** 选择、**q** 退出。标准输入来自管道时，可以按提示输入编号。编辑时，直接回车保留该字段的原值。通过菜单删除时输入 `y` 确认，直接回车取消。

连接使用系统 OpenSSH 的密码认证。程序直接传入保存的主机、端口和用户名，并通过 `SSH_ASKPASS` 提供密码。连接使用 OpenSSH 的默认配置及程序指定的选项，因此 `~/.ssh/config` 中的主机别名和跳板机配置不会应用。OpenSSH 会记录首次连接的主机密钥，并在已记录的密钥发生变化时拒绝连接。

## 配置与迁移

| 路径 | 用途 |
| --- | --- |
| `~/.sshpass/profiles.json` | 保存配置及使用 AES-256-GCM 加密后的密码 |
| `~/.sshpass/key` | 随机生成的本地加密密钥 |
| `~/.sshpass/profiles.lock` | 串行化配置写入 |

配置文件和密钥文件的权限均为 `0600`。同时取得这两个文件的人可以解密密码。备份时应限制访问权限，密钥丢失后无法恢复原密码。

从旧版升级后，运行 `sshpass list` 即可触发自动迁移。旧版在 macOS 上使用 `~/Library/Application Support/sshpass/profiles.json`，在 Linux 上使用 `$XDG_CONFIG_HOME/sshpass/profiles.json`，未设置该变量时使用 `~/.config/sshpass/profiles.json`。程序验证新配置可解密且内容一致后，会删除旧的明文文件。如果新旧配置同时存在且内容不同，程序会保留两个文件并提示路径。

## 开发与验证

- [main.go](main.go) 处理命令、配置增删改和 OpenSSH 调用。
- [terminal.go](terminal.go) 管理终端模式和交互选择菜单。
- [storage.go](storage.go) 负责配置读写、加密和旧配置迁移。
- [smoke_test.go](smoke_test.go) 覆盖配置生命周期、用户名保存、加密迁移和 OpenSSH 调用参数。

```sh
go test ./...
go vet ./...
```

测试使用临时配置和模拟的 SSH 客户端，无需访问真实服务器。
