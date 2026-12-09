# sshpass

管理 SSH 账号密码。在终端中按上下方向键选择配置，按 Enter 连接，按 q 退出。非交互式输入仍支持按编号选择。支持 macOS 和 Linux，需要 Go 1.22 或更高版本、OpenSSH 客户端（支持 `SSH_ASKPASS_REQUIRE`）以及 `stty`。

```sh
go build -o sshpass .
./sshpass add 测试服务器
./sshpass
./sshpass list
./sshpass edit               # 从菜单选择配置并编辑
./sshpass delete             # 从菜单选择配置并确认删除
```

也可以在 `edit` 或 `delete` 后直接传入配置名。新增时依次输入主机、端口、账号和密码，默认端口为 22。编辑时直接回车保留原值。交互式终端中的密码输入不会回显。运行 `go install .` 后，将 Go 的安装目录加入 `PATH` 即可直接运行 `sshpass`。

配置保存在 `~/.sshpass/profiles.json`。密码使用 AES-256-GCM 加密，随机密钥保存在 `~/.sshpass/key`，两个文件的权限均为 `0600`。安装后直接运行即可读取配置。能同时读取配置和密钥的一方也能解密密码，丢失密钥后需要重新录入密码。

升级后首次运行会自动迁移旧配置。程序验证新文件可解密且内容一致后，会删除旧的明文文件。如果新旧配置同时存在且内容不同，程序会保留两个文件并提示路径。

连接使用 SSH 密码认证。OpenSSH 首次连接时会记录主机密钥，后续发现密钥变化时会拒绝连接。连接参数由本程序管理，使用独立于 `~/.ssh/config` 的 OpenSSH 默认设置。
