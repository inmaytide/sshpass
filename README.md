# sshpass

[![Go 1.22+](https://img.shields.io/badge/Go-1.22%2B-00ADD8.svg)](https://go.dev/)
[![OpenSSH 8.4+](https://img.shields.io/badge/OpenSSH-8.4%2B-brightgreen.svg)](https://www.openssh.org/releasenotes.html)
[![License MIT](https://img.shields.io/badge/License-MIT-blue.svg)](LICENSE)

`sshpass` 是一款用 Go 编写的 SSH 连接管理工具。给常用服务器起个名字，保存连接信息后，就能从菜单中选择服务器登录，也可以按名称或 IP 直接连接。

## 🚀 快速开始

在 macOS 或 Linux 上，准备好 Go 1.22+、OpenSSH 8.4+ 和 `stty`，然后在仓库根目录执行以下命令。

```sh
go build -o sshpass .
./sshpass add staging
./sshpass
```

按提示填写 `staging` 的连接信息。保存后，在菜单中用 **↑ / ↓** 选中 `staging`，按 **Enter** 登录。

| 提示项 | 填写说明 | 默认值 |
| --- | --- | --- |
| `Host` | 服务器的主机名或 IP 地址 | 必填 |
| `Port` | SSH 端口 | `22` |
| `Username` | 远程登录用户名 | 必填 |
| `Group` | 分组名称 | `default` |
| `Authentication` | 输入 `password` 使用密码，或输入 `key` 使用私钥 | `password` |

有默认值的字段可直接按 **Enter**。选择认证方式后，按提示输入密码或私钥路径。

### 安装到 PATH

如需在任意目录运行 `sshpass`，请在仓库根目录执行 `go install .`，并将安装目录加入 `PATH`。运行 `go env GOBIN` 可查看安装目录。若输出为空，默认目录为 `$(go env GOPATH)/bin`。

下文示例使用 `sshpass`。如果只在本地构建了程序，请在仓库根目录使用 `./sshpass`。如果系统中已有同名命令，可用 `command -v sshpass` 核对路径。

### 检查环境

```sh
go version
ssh -V
command -v stty
./sshpass --help
```

- **构建与测试**需要 Go 1.22 或更高版本。项目使用纯 Go 驱动 `modernc.org/sqlite`，无需安装 SQLite 或启用 CGO。
- **运行时**需确保 `PATH` 中有 `ssh` 和 `stty`。自动传递密码依赖 [OpenSSH 8.4](https://www.openssh.org/releasenotes.html) 引入的 `SSH_ASKPASS_REQUIRE`。系统自带的 `stty` 用于菜单导航和关闭密码回显。
- **服务端**需允许目标账号使用所选认证方式。使用私钥时，请先为该账号授权对应的公钥。

## 🛠️ 命令速查

| 命令 | 用途 |
| --- | --- |
| `sshpass` / `sshpass -c` | 打开配置菜单并连接 |
| `sshpass -c NAME/IP [-g GROUP]` | 按名称或 IP 直接连接已保存的配置 |
| `sshpass list` / `sshpass -l` | 列出配置名称和连接地址 |
| `sshpass add NAME` / `sshpass -a NAME` | 创建具名配置 |
| `sshpass edit [NAME]` / `sshpass -e [NAME/IP]` | 编辑配置，省略目标时从菜单选择 |
| `sshpass delete [NAME]` / `sshpass -d [NAME/IP]` | 删除配置，省略目标时从菜单选择 |
| `sshpass --help` | 查看用法 |

> **删除前请核对目标。** 指定名称或 IP 时，程序会直接删除匹配的配置。通过菜单删除时，输入 `y` 确认，直接按 **Enter** 取消。

### 分组与匹配顺序

不同分组可以使用相同的配置名。未设置分组的旧配置归入 `default`。可在命令前后使用 `-g GROUP` 限定查找范围。

```sh
sshpass -l -g prod
sshpass -c staging -g prod
```

第一条命令列出分组名包含 `prod` 的配置，例如 `Production` 和 `cn-prod`。筛选时忽略大小写，连接菜单、编辑和删除也遵循这一规则。新增配置时，`-g` 用于设置分组的默认值。

第二条命令在筛选结果中直接连接 `staging`。当多条配置匹配时，`-c` 按以下顺序选择目标。

1. 先按配置名查找，找不到时再按主机地址查找。
2. 在同类匹配项中，优先选择分组名与 `-g` 参数完全一致的配置。
3. 如果未指定 `-g`，或没有完全匹配的分组，则按配置保存顺序选择第一条匹配项。

### 执行远程命令

将整条命令作为一个参数传给 `-c NAME/IP`。建议用单引号，避免本地 Shell 提前展开变量或执行管道。

```sh
sshpass -c staging 'df -h'
sshpass -g prod -c 192.0.2.1 'echo "$HOME" && hostname'
sshpass -c staging -t 'cd /opt/app && exec bash -i'
```

前两条命令执行完即断开，程序返回 SSH 的退出码。第三条用 `-t` 分配远程终端，切换目录后进入交互式 Bash。省略命令时仍按原方式登录。目标匹配顺序与直接登录相同，执行前请核对分组和主机。

### 菜单操作

连接、编辑和删除菜单共用以下快捷键。

| 按键 | 操作 |
| --- | --- |
| **↑ / ↓** | 上下移动 |
| **Enter** | 选中当前配置 |
| **/** | 开始输入筛选词，按配置名、分组、主机或用户名实时筛选，忽略大小写 |
| **Backspace** | 删除最后一个字符 |
| **Ctrl+U** | 清空筛选词，恢复列表 |
| **q** | 退出菜单 |

标准输入来自管道时，可按提示输入编号。编辑配置时，直接按 **Enter** 保留当前字段的值。

## 🔑 登录方式

- **密码登录**（`password`）为默认方式。交互式终端不会回显密码。连接时，程序通过 `SSH_ASKPASS` 将密码传给 OpenSSH。
- **私钥登录**（`key`）只保存私钥路径，例如 `~/.ssh/id_ed25519`。OpenSSH 负责读取私钥。如果私钥受口令保护，可通过 `ssh-agent` 使用已解锁的私钥，或按终端提示输入口令。

使用 `sshpass edit [NAME]` 从密码登录切换到私钥登录时，程序会清除已保存的账号密码。切回密码登录时，需重新输入密码。

连接使用 OpenSSH 的默认配置及程序指定的选项，因此 `~/.ssh/config` 中的主机别名和跳板机配置不会应用。OpenSSH 会记录首次连接的主机密钥，并在已记录的密钥发生变化时拒绝连接。

## ⚙️ 配置与迁移

| 路径 | 用途 |
| --- | --- |
| `~/.sshpass/profiles.db` | 保存配置、私钥路径或使用 AES-256-GCM 加密后的密码 |
| `~/.sshpass/key` | 有密码需要保存时随机生成的本地加密密钥 |

### 备份与恢复

备份前请退出所有正在写入配置的进程，同时保存 `profiles.db` 和 `key`（如有）。两个文件的权限均为 `0600`。

> **请限制备份的访问权限。** 同时持有数据库和密钥的人可以解密密码。丢失密钥后，无法从数据库恢复原密码。

### 从旧版本升级

升级前请退出旧版本，升级后请勿交替使用新旧版本。首次访问配置时，程序会自动导入旧数据。若两份旧配置内容冲突，程序会中止导入。

| 旧配置位置 | 导入成功后的处理 |
| --- | --- |
| `~/.sshpass/profiles.json` | 保留原文件作为升级前的备份 |
| 系统配置目录下的 `sshpass/profiles.json` | 移除包含明文密码的旧文件 |

导入成功后，程序只使用数据库。**如果删除数据库，下次启动时程序会重新导入仍保留的旧备份。**

### 存储细节

程序通过 SQLite 事务处理并发写入，增删改只涉及目标记录。配置名和主机地址均已建立索引。列出配置时无需解密密码，编辑或使用密码登录时只解密选中的记录。旧版的 `profiles.lock` 已停用。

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
