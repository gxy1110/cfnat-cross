# CFnat Cross

Cloudflare 优选 IP + TCP 中转 + 定时下发，**一个 Go 二进制跑遍全平台**（Linux / Windows / macOS / FreeBSD / ARM / x86 / 树莓派）。

这是对 [cmliu/CFnat-Windows-GUI](https://github.com/cmliu/CFnat-Windows-GUI) 的重构：保留 cfnat 的核心效果（实时优选 Cloudflare 边缘 IP、把本地端口转发到当前最优 IP、按数据中心筛选），去掉 Windows Forms 和 `.exe` 依赖，补上定时任务、Web 管理界面、结果下发和 systemd 部署。

> 参考了 [cmliu/SubsCheck-Win-GUI](https://github.com/cmliu/SubsCheck-Win-GUI) 的“配置持久化 + 实时日志 + 历史数据”交互，以及 [byJoey/yx-tools](https://github.com/byJoey/yx-tools) 的“单二进制 + 内嵌网页 + cron + 上报”结构。

![管理界面](docs/screenshot.png)

---

## 为什么需要重构

- **上游 cfnat 仓库已不可访问**：`https://github.com/cmliu/cfnat` 返回 404，原程序只有编译好的二进制。
- **cfnat 现在很可能启动即失效**：它启动时会请求 `https://speed.cloudflare.com/locations`，该接口目前返回 `403 / {}`，原程序按数组解析 JSON 会直接报 `cannot unmarshal object into Go value of type []main.location`，随后无法完成优选。本项目不依赖该接口，数据中心直接从响应头 `CF-Ray` 识别。
- **Windows GUI 无法在树莓派上跑**：C# WinForms + `cfnat-windows-*.exe` 只能运行在 Windows；Linux/ARM 需要另找二进制，且没有定时任务和下发能力。
- **“优选完”不等于“用得上”**：原 GUI 只负责把 cfnat 跑起来，IP 结果留在本地 CSV 里。树莓派场景需要定时优选、自动更新转发池、把最优 IP 推到 DNS / GitHub / Webhook / 订阅。

## 功能

- **优选**：官方 IPv4/IPv6 网段随机抽样，TCP + TLS + HTTP 验证，按 `CF-Ray` 识别数据中心，支持延迟上限、地区筛选、下载测速；排序可选延迟优先、速度优先或“延迟 60% + 速度 40%”综合得分。
- **数据中心多选**：支持中文城市名、机场码、国家/地区搜索，点击可多选，类似 yx-tools 但支持一次选多个。
- **中转**：本地监听 TCP 端口，把连接负载均衡到当前最优 IP；连接失败自动换 IP，IP 池定时热更新，不中断已有连接。
- **定时**：标准 5 段 cron 或固定间隔（`30m`、`6h`、`1d`），带随机抖动；启动时可按需立即优选。
- **下发**：本地 `best.txt / best.csv / best.json`、Webhook、GitHub 仓库、Cloudflare DNS、[cfnew](https://github.com/byJoey/cfnew) 面板、订阅模板（`/sub/<token>`）。
- **管理**：内嵌 Web UI（实时进度、IP 池、连接数/流量、日志、全部参数在线修改），无需安装前端依赖。
- **网络模式**：概览页一键切换树莓派的 `netmode`（直连 / 旁路由 / 切换），切换前有确认提示，优选进行中会拒绝切换。
- **主题**：亮色 / 暗色一键切换，默认跟随系统，选择保存在浏览器本地。
- **兼容**：`-colo -delay -ipnum -num -task -port -tls -code -domain -ips -random` 与 cfnat 参数含义一致，可直接替换启动命令。
- **部署**：systemd 一键安装、Docker、交叉编译脚本、GitHub Actions 多平台 Release。

## 快速开始

### 树莓派 / Debian（推荐）

```bash
# 1. 在电脑上交叉编译（或从 Release 下载 cfnat_*_linux_arm64）
./scripts/build.sh

# 2. 传到树莓派（文件名以实际构建产物为准）
scp dist/cfnat_*_linux_arm64 root@192.168.31.23:/tmp/cfnat

# 3. 在树莓派上安装
sudo /tmp/cfnat config init -data-dir /var/lib/cfnat
sudo install -m 0755 /tmp/cfnat /opt/cfnat/cfnat
sudo /opt/cfnat/cfnat service install -data-dir /var/lib/cfnat -bin /opt/cfnat/cfnat

# 4. 确认是直连网络（优选需要）
netmode static      # 如果你有类似的旁路由切换脚本；没有就确保默认网关是主路由

# 5. 打开管理界面
# http://树莓派IP:8080
```

更省事的方式：

```bash
sudo ./scripts/install.sh --bin dist/cfnat_1.0.5_linux_arm64
```

### 直接运行（任意平台）

```bash
./cfnat                  # 常驻：优选 + 转发 + 定时 + 管理界面
./cfnat scan -colo HKG -delay 500 -ipnum 20
./cfnat serve -addr 0.0.0.0:1234 -scan
```

Windows 双击或命令行运行 `cfnat.exe` 即可，管理界面同样在 `http://127.0.0.1:8080`；开机自启用“任务计划程序”调用 `cfnat.exe run -data-dir C:\cfnat-data`。

### Docker

```bash
docker compose up -d
# 或
docker run -d --name cfnat-cross --restart unless-stopped \
  -p 8080:8080 -p 1234:1234 -v cfnat-data:/data cfnat-cross:latest
```

## 树莓派部署要点

### 1. 优选必须直连

cfnat 的原理是直接 TCP 连接 Cloudflare 的边缘 IP，通过真实握手延迟判断优劣。如果树莓派默认网关是旁路由（透明代理），所有“直连”都会被代理接管，测出来的延迟和实际链路不一致，转发也会绕路。

部署时二选一：

**方案 A：整机直连（简单）**

```bash
netmode static     # 默认网关改为主路由 192.168.31.1
# 需要恢复旁路由时
netmode dhcp
```

**方案 B：保持 DHCP，只让优选/转发流量直连**

在配置的 `hooks` 里让扫描前后自动切换：

```json
"hooks": {
  "pre_scan": "/usr/local/sbin/netmode static",
  "post_scan": "/usr/local/sbin/netmode dhcp",
  "timeout": 60
}
```

但注意：`post_scan` 切回 DHCP 后，**转发服务的出站也会走透明代理**，最优 IP 的意义会被削弱。更彻底的做法是给 Cloudflare 网段加策略路由（见文末 FAQ），或者像本机部署一样长期保持 static。

### 2. 服务管理

```bash
systemctl status cfnat-cross
journalctl -u cfnat-cross -f
systemctl restart cfnat-cross
```

### 3. 端口

| 端口 | 用途 |
| --- | --- |
| `8080/tcp` | 管理界面（可在配置里改，建议加用户名密码） |
| `1234/tcp` | 转发端口，客户端节点地址填 `树莓派IP:1234` |

## 参数

`scan / once / serve` 兼容 cfnat 的参数：

| 参数 | 说明 | 默认 |
| --- | --- | --- |
| `-colo` | 数据中心，逗号分隔，如 `HKG,SJC,LAX`；留空不限 | 空 |
| `-delay` | 有效延迟上限（毫秒） | 600 |
| `-ipnum` | 提取的有效 IP 数 | 20 |
| `-num` | 参与负载均衡的 IP 数 | 10 |
| `-task` | 最大并发 | 200 |
| `-port` | 转发目标端口 | 443 |
| `-tls` | 目标端口是否为 TLS | true |
| `-code` | 期望 HTTP 状态码 | 200 |
| `-domain` | 校验域名（SNI/Host） | `cloudflaremirrors.com/debian` |
| `-ips` | `4` 或 `6` | 4 |
| `-random` | 随机抽样 / 展开完整网段 | true |

扩展参数：

| 参数 | 说明 | 默认 |
| --- | --- | --- |
| `-sample` | 随机抽样数量 | 4096 |
| `-timeout` | 单 IP 总超时（毫秒） | 3000 |
| `-f` | 自定义 IP 列表（IP / IP:端口 / CIDR，`#` 注释） | 空 |
| `-speed` | 下载测速（默认关闭，开启后会消耗较多流量） | false |
| `-speed-url` | 测速地址 | `cloudflaremirrors.com/debian/ls-lR.gz` |
| `-speed-top` | 测速 IP 数 | 10 |
| `-speed-time` | 单 IP 测速秒数 | 3 |
| `-min-speed` | 最低下载速度 MB/s | 0 |
| `-rank` | 排序依据：`latency` / `speed` / `score` | latency |
| `-max-runtime` | 整轮最长秒数 | 0（不限） |
| `-data-dir` | 数据目录 | `./data` |
| `-listen` | 临时覆盖管理界面监听地址 | 空 |

## 配置

默认配置在 `<data-dir>/config.json`，Web UI 的“参数设置”与文件一一对应。最小可用配置：

```json
{
  "web":   { "enabled": true, "listen": "0.0.0.0:8080" },
  "scan":  { "delay": 500, "ipnum": 20, "num": 10, "task": 200,
             "port": 443, "tls": true, "domain": "cloudflaremirrors.com/debian" },
  "serve": { "enabled": true, "addr": "0.0.0.0:1234" },
  "schedule": { "enabled": true, "cron": "0 */6 * * *" }
}
```

完整字段见 `examples/config.json`，或直接在 Web UI 里改。

### 关键项

- `scan.delay`：越大越容易选出 IP，但质量下降。移动/广电常用 `HKG`，电信/联通可试 `SJC,LAX`，留空表示不限。
- `scan.sample`：随机抽样数量。4096 在树莓派上约 30–70 秒；想更快可降到 1024。
- `scan.speed_test`：默认关闭。开启后对延迟最低的 N 个 IP 做下载测速，结果只用于展示、`min_speed` 过滤和排序。测速会消耗流量（10 个 IP × 3 秒，约几十 MB），移动网络慎用。
- `scan.rank`：排序依据。
  - `latency`：延迟优先（默认），速度只作为同延迟时的并列参考；
  - `speed`：下载速度优先，未测出速度的 IP 排在最后；
  - `score`：综合得分 = 延迟归一化 × 60% + 速度归一化 × 40%，得分高者优先。
  选择 `speed` / `score` 时建议开启 `speed_test`，否则代码会记录警告并退化为延迟排序；由于只对前 `speed_top` 个低延迟 IP 测速，想覆盖更多候选可调大 `speed_top`。
  选出的前 `num` 个 IP 仍按 `serve.strategy`（默认 `least-conn`）分配连接，不是在每个连接上按速度加权；想始终只用一个最优 IP，把 `num` 设为 `1` 即可。
- `scan.speed_url`：默认用 `https://cloudflaremirrors.com/debian/ls-lR.gz`。不要用 `speed.cloudflare.com/__down`，该接口对同一出口 IP 的短时间多次请求会返回 `429`。
- `serve.strategy`：`least-conn`（默认）/ `round-robin` / `random`。
- `schedule.interval`：填了它就会覆盖 cron，例如 `6h`。`schedule.jitter` 用来避免整点并发。
- `network.command`：概览页“直连 / 旁路由 / 切换”调用的脚本，默认 `/usr/local/sbin/netmode`；非树莓派平台把 `network.enabled` 设为 `false` 即可隐藏能力。
- `network.timeout`：执行 netmode 的超时时间，默认 30 秒（脚本内部本身会等待约 5 秒应用网络配置）。

### 数据中心搜索与多选

“数据中心”不是纯文本框，而是一个可搜索的多选组件：

- 输入中文城市名（如 `美国`、`香港`）、机场码（`LAX`、`HKG`）或国家/地区即可过滤；
- 点击条目多选，选中的机场码以标签显示，可单独删除或一键清空；
- “全选结果”可以一次选中当前搜索结果（例如一次选中美国全部 23 个机场）；
- 输入不存在的 2–4 位机场码后按 Enter 可自定义添加；
- 留空表示不限地区。

![数据中心多选](docs/colo-select.png)

## 下发最优 IP

每次优选成功（或点“立即下发”）都会执行所有启用的下发目标：

| 类型 | 说明 |
| --- | --- |
| 本地文件 | `best.txt`（`IP:端口` 每行一条）、`best.csv`、`best.json`，始终写入 |
| Webhook | POST/GET/PUT 到自定义 URL；可自定义 headers 和请求体模板 |
| GitHub | 写入 `owner/repo` 的指定文件，内容为 `IP:端口#HKG-123ms` |
| Cloudflare DNS | 把域名 A/AAAA 记录改成当前最优 IP（建议 `proxied=false`） |
| cfnew | 上报到 byJoey/cfnew 的 `/UUID/api/preferred-ips`，edgetunnel 的 ADD 列表会自动更新 |
| 订阅 | 用模板生成文本，通过 `http://树莓派:8080/sub/<token>` 提供给客户端 |

Webhook 模板占位符：`{{json}} {{text}} {{ips}} {{count}} {{time}}`。订阅模板占位符：`{{ips}} {{ip}} {{port}} {{addr}} {{name}} {{colo}} {{delay}} {{count}} {{time}}`。

示例：把最优 IP 写到 Cloudflare DNS，客户端节点地址直接填 `best.example.com`：

```json
"publish": {
  "cloudflare": {
    "enabled": true,
    "api_token": "…",
    "zone_id": "…",
    "record": "best.example.com",
    "type": "A",
    "proxied": false,
    "ttl": 60
  }
}
```

## 与 cfnat 的行为对照

| cfnat | 本项目 |
| --- | --- |
| 启动后扫描 IP，监听 `0.0.0.0:1234` | 相同 |
| 按 `-colo` 过滤，从 `CF-Ray` 读数据中心 | 相同 |
| 延迟超过 `-delay` 丢弃 | 相同 |
| `-ipnum` 个有效 IP、`-num` 个参与负载 | 相同 |
| 上游 `locations.json` 接口挂了就无法启动 | 不依赖该接口；官方网段内置兜底，`CF-Ray` 识别机房 |
| 二进制只在 Windows GUI 里分发 | 单二进制 + Web UI，全平台 |
| 无定时、无下发 | cron、Webhook / GitHub / CF DNS / cfnew / 订阅 |
| 无历史与实时日志 | 历史 50 次、SSE/轮询日志、连接与流量统计 |

## 架构

```text
┌────────────── Web UI / CLI ──────────────┐
│  参数设置  立即优选  日志  结果  下发     │
└───────────────┬──────────────────────────┘
                │
        ┌───────▼────────┐
        │   App / 调度器  │  cron / interval / hooks
        └───┬────────┬────┘
            │        │
   ┌────────▼──┐  ┌──▼─────────┐
   │  Scanner  │  │  Publisher │ → file / webhook / GitHub
   │ 延迟/测速 │  │  下发       │ → Cloudflare DNS / cfnew / sub
   └────┬──────┘  └────────────┘
        │ 优选结果
   ┌────▼──────┐
   │  IP Pool  │  负载均衡 / 失败冷却 / 热替换
   └────┬──────┘
   ┌────▼──────┐
   │   Proxy   │  监听 1234，TCP 透传到最优 IP
   └───────────┘
```

代码结构：

```text
main.go                     CLI
internal/config             配置默认值/校验/密钥掩码
internal/scanner            抽样、握手、CF-Ray、下载测速
internal/pool               并发安全 IP 池、调度、故障冷却
internal/proxy              TCP 转发、连接统计
internal/cron               5 段 cron 解析
internal/publish            本地文件与 5 种远端下发
internal/app                编排、定时、Web API
internal/webui              内嵌 HTML/CSS/JS
internal/service            systemd 安装
```

## 构建

```bash
# Linux / macOS / Git Bash
./scripts/build.sh

# Windows PowerShell
.\build.ps1
```

产物在 `dist/`，包含 linux/amd64、linux/arm64、linux/armv7、linux/386、windows/amd64、windows/arm64、darwin/amd64、darwin/arm64、freebsd/amd64，以及 `checksums.txt`。

只构建本机：

```bash
go build -o cfnat .
```

## HTTP API

Web UI 使用同一套接口，局域网脚本也可以直接调用：

| 方法 | 路径 | 说明 |
| --- | --- | --- |
| GET | `/api/status` | 运行状态、IP 池、进度、历史 |
| POST | `/api/scan` | 触发一次优选（异步，202；已有任务时 409） |
| GET | `/api/netmode` | 当前网络模式（static/dhcp/unknown） |
| POST | `/api/netmode` | 切换模式，body `{"mode":"static"}` / `dhcp` / `toggle` |
| PUT | `/api/config` | 保存配置（传完整 JSON） |
| POST | `/api/publish` | 用当前结果重新执行下发 |
| GET | `/api/logs?since=0` | 日志 |
| GET | `/api/events` | 日志 SSE |
| GET | `/sub/<token>` | 订阅（需在配置里启用并设置 token） |

## 常见问题

**Q：优选结果很少或为 0？**
把 `scan.delay` 调到 `800`，`sample` 调到 `8192`，或指定 `-colo HKG`。先确认树莓派是直连（`ip route` 的默认网关是主路由）。

**Q：cfnat 还能用吗？**
原二进制在 `locations` 接口改版后会报 JSON 解析错误。本项目已绕开该接口；如果你必须用原版，可把 `locations.json` 放到工作目录，但无法解决接口长期变更。

**Q：转发端口需要开防火墙吗？**
局域网使用只需放行 `1234/tcp` 和 `8080/tcp`。不要直接把 8080 暴露到公网；如要远程管理，请在 `web` 里设置用户名密码，并用反向代理加 TLS。

**Q：能不能让树莓派保持 DHCP，只让 CF 流量直连？**
可以，给 Cloudflare 官方网段加策略路由，例如：

```bash
for cidr in $(curl -s https://www.cloudflare.com/ips-v4); do
  ip route add "$cidr" via 192.168.31.1 dev end0
done
```

把它写进 systemd/networkd 的 `[Route]` 段即可长期生效。这样旁路由的其他流量不受影响，优选与转发走主路由。

**Q：开启下载测速后全是 `—` 或 0？**
Cloudflare 的 `speed.cloudflare.com/__down` 对短时间大量请求会返回 `429 Too Many Requests`。本项目默认改用 `cloudflaremirrors.com` 的大文件；如果你自定义了测速地址，请换一个 Cloudflare 加速的大文件，或在配置里把 `speed_test` 关掉。延迟优选本身不需要下载测速。

**Q：概览页的“直连 / 旁路由 / 切换”按钮是做什么的？**
它调用配置里的 `network.command`（默认 `/usr/local/sbin/netmode`），等价于在 Pi 上执行 `netmode static|dhcp|toggle`。切换会短暂断网，优选进行中会返回 409 拒绝切换。切到“旁路由”后 Pi 的出站会走透明代理，`1234` 中转和优选都可能失真；只在需要恢复旁路由时才切。

**Q：日志在哪里？**
`journalctl -u cfnat-cross -f`，或 `<data-dir>/cfnat.log`；Web UI “运行日志”实时显示。

**Q：如何升级？**
替换 `/opt/cfnat/cfnat` 后 `systemctl restart cfnat-cross`，配置和数据都在 `/var/lib/cfnat` 不受影响。

## 致谢

- [cmliu/CFnat-Windows-GUI](https://github.com/cmliu/CFnat-Windows-GUI)：cfnat 的 GUI 与参数定义，本项目的起点。
- [cmliu/CFnat-Docker](https://github.com/cmliu/CFnat-Docker)：多架构打包思路与默认参数。
- [byJoey/yx-tools](https://github.com/byJoey/yx-tools)：单二进制 + 内嵌 Web + cron + 上报的产品结构。
- [byJoey/cfnew](https://github.com/byJoey/cfnew)：优选 IP API。
- [XIU2/CloudflareSpeedTest](https://github.com/XIU2/CloudflareSpeedTest)：测速思路。

## 许可

GPL-3.0，与上游 CFnat-Windows-GUI 保持一致。详见 [LICENSE](LICENSE)。
