# CF 优选

本地定期抓取 Cloudflare 优选 IP 来源、在本地分别做延迟测试与测速，并对外提供可直接导入客户端的订阅链接。Go 单二进制，前端静态资源内嵌，深色极简界面。

## 能力

- 定时拉取来源列表（内置约 130 个来源，可在界面增删/启停/批量操作；来源类型分为 CDN 与中转，分组是独立的筛选属性，支持 IPv4 / IPv6 / 域名 / WARP 及多种中转格式）
- 测试任务可自定义：在「任务」页新增多个延迟测试 / 测速任务，每个任务可单独设置地区、调度（固定间隔或 Cron）、并发、超时、每轮上限、每地区保底、代理；测速任务还可设置测速流量、仅测延迟通过的节点、延迟上限。测试任务串行执行，互不冲突但不会同时运行
- 多地区测试按「每地区保底 + 剩余名额均衡分配」挑选节点：每个地区先取满保底（小地区按实际候选数封顶），剩余名额在还有候选的地区之间均分；节点按最久没测过优先轮转，也可改为随机抽取
- 测试超时不计入每轮名额：超时节点会标记出来，并在同一轮内自动补选其他候选，直到有效测试数达到每轮上限或候选耗尽
- 来源拉取可单独勾选是否走代理；更新失败或解析到 0 条时保留旧候选，不覆盖
- 订阅接口 `/sub`：按地区、数量、端口、延迟上限、速度下限、排序优先级等条件过滤
- 来源更新调度、代理、地区置顶、SNI 等在「设置」页修改即保存生效；结果保留时长在「订阅」页修改
- 数据保存在 `/data` 目录（JSON 文件），容器重建不丢

## 运行

Docker：

```bash
docker run -d --name cf-best-ip \
  -p 17878:17878 \
  -e WEB_PORT=17878 \
  -e TZ=Asia/Shanghai \
  -v $(pwd)/data:/data \
  ghcr.io/majosissi/cf-best-ip:latest
```

想换端口时同时改 `-e WEB_PORT=8080 -p 8080:8080` 即可。

时区由 `TZ` 决定（例如 `TZ=Asia/Shanghai`），影响定时任务的触发时间与订阅里的 `{日期}`；镜像内已内置时区数据，不设置时默认 UTC。

容器入口脚本在 root 启动时会自动修正挂载目录 `/data` 的属主（65532）并降权到非 root 运行；也可以用 `--user $(id -u):$(id -g)` 以你自己的用户身份运行。

本地：

```bash
go run . -addr :17878 -data ./data
```

环境变量：`WEB_PORT`（Web 端口，默认 `17878`，未设置 `CFBEST_ADDR` 时生效）、`CFBEST_ADDR`（完整监听地址，默认 `:17878`，优先于 `WEB_PORT`）、`CFBEST_DATA`（默认 `/data`）。

## 订阅

订阅在 Web 界面创建并保存，每个订阅有唯一 ID（如 `s01`），对外链接固定为 `/sub/{id}`；名称只作备注，修改名称或配置后链接不变。`GET /sub/{id}` 每次请求按该订阅最新配置实时生成节点列表。多个订阅互不影响。

```
GET /sub/{id}          # 订阅输出
POST /api/sub/preview  # 调试：提交订阅配置，返回数量与前 12 行
```

| 配置字段 | 取值 | 说明 |
| --- | --- | --- |
| `type` | `cdn`（默认）/ `relay` / `all` | 输出类型：CDN、中转，或两者都输出 |
| `regions` | `all` 或逗号分隔的两位地区代码（`HK,JP`） | 不传默认 all |
| `cdnN` | 0–1000 | 每地区 CDN 数量；与 `cdnRn` 至少填一个 |
| `cdnRn` | `CC.数量` 逗号分隔（`HK.5,US.3`） | 按地区单独指定 CDN 数量，0 表示不输出该地区 |
| `cdnMs` | ≥0 | CDN TLS 握手延迟上限 |
| `cdnMbps` | ≥0 | CDN 测速下限 |
| `cdnPorts` | `all` / `443` / `tls` | CDN 端口限制 |
| `cdnSort` | `speed`（默认）/ `latency` | CDN 截取优先级 |
| `relayN` | 0–1000 | 每地区中转数量；与 `relayRn` 至少填一个 |
| `relayRn` | `CC.数量` 逗号分隔 | 按地区单独指定中转数量 |
| `relayMs` | ≥0 | 本机到中转的 TCP 延迟上限 |
| `relayPorts` | `all` / `443` / `tls` | 中转端口限制 |
| `relaySort` | `latency`（默认）/ `source` | 中转截取优先级：延迟优先 / 来源顺序 |
| `stack` | `6` | 仅输出 IPv6（CDN） |
| `fmt` | 备注模板 | 对 CDN 与中转都生效，支持 `{地区} {代码} {序号} {延迟} {网速} {运营商} {来源} {端口} {日期} {标签} {旗帜}` |

`type=cdn` 只输出至少通过一次测试（延迟或测速）的 CDN 节点；`type=relay` 只输出中转，按本机 TCP 延迟（`relayMs`）筛选，测过不通（`relayAt` 已设置且未通过）的中转不会输出，未测试的中转原样保留；`type=all` 两段分别使用 `cdn*` 与 `relay*` 参数，互不占用名额。两类节点参数后缀一致：`N` 每地区数量、`Rn` 按地区覆盖、`Ms` 延迟上限、`Ports` 端口、`Sort` 优先级。配置不合法时保存返回 400 错误说明；`/sub/{id}` 输出为空时返回 503 注释。

## 接口

- `GET/POST /api/subs` 订阅列表/新建（`name` + 上表配置字段）
- `PUT/DELETE /api/subs/{id}` 修改/删除订阅（ID 不变）
- `GET /sub/{id}` 订阅输出
- `GET /api/overview` 总览（状态、统计、地区分布）
- `GET /api/results?sort=&q=&region=&type=&status=&minSpeed=&maxLatency=&page=&pageSize=` 结果列表
- `GET /api/regions` 地区汇总
- `GET/POST /api/sources` 来源列表/新增（`name` `url` `type=cdn|relay` `group` `format` `region`）
- `PUT/DELETE /api/sources/{id}` 修改/删除来源
- `POST /api/sources/batch` 批量启用/停用/删除来源（`ids`、`action=enable|disable|delete`）
- `GET /api/sources/preview?id=` 读取本地缓存的来源原始内容并解析预览；`POST /api/sources/preview` 在线抓取新参数预览
- `POST /api/refresh` 立即更新来源
- `POST /api/latency` 立即测延迟（执行第一个延迟任务）
- `POST /api/speed` 立即测速（执行第一个测速任务）
- `GET/POST /api/tasks` 任务列表/新增（`name` `type`（latency/speed/relay）`regions` `mode` `intervalMin` `cron` `concurrency` `timeoutSec` `limit` `minPerRegion` `randomize` `bytes` `maxLatencyMs` `requireLatency` `proxy` `enabled`）
- `PUT/DELETE /api/tasks/{id}` 修改/删除任务
- `POST /api/tasks/{id}/run` 把任务加入执行队列（任务串行执行）
- `GET/PUT /api/config` 读取/保存设置

## 镜像构建与发布

`.github/workflows/docker.yml`：推送到 `main` 或手动 `workflow_dispatch` 时，先跑 `go test ./...`，再构建 `linux/amd64` 与 `linux/arm64` 镜像推送到 `ghcr.io/<owner>/<repo>:latest`，只保留 `latest` 标签。
