# 流量统计

流量展示在现有仪表盘和使用记录的统计卡片、账号与请求表格中，不提供独立的「流量统计」页面或侧边栏入口。旧趋势与分页接口保持移除。

- **账号管理**：默认显示「流量」列，每个账号显示今日、本月的上游接收（↓）和发送（↑）。支持原有列显隐设置，隐藏后不查询。只批量查询当前页的账号，随列表加载、分页、筛选、手动刷新和自动刷新更新。
- **使用记录**：管理员和普通用户的表格均增加「流量」列，默认按客户端视角显示上传（橙色 ↑）和下载（蓝色 ↓）；悬浮在旁边的信息图标上可查看 sub2api 向上游发送、从上游接收的明细。客户端上传对应 `client_received_bytes`，下载对应 `client_sent_bytes`。Excel / CSV 导出仍附带四个原始字节数。
- **历史记录**：升级前没有保存请求流量，显示 `—`；已测量且确实没有传输的数据才显示 `0 B`。不通过 token 数估算，也不回填旧记录。

## 顶部统计卡片

- 管理员仪表盘显示今日客户端上传、下载，上游明细在提示中。使用 `GET /api/v1/admin/traffic/summary` 读取现有按日汇总，包括失败请求及重试；不扫描使用记录。日期按采集元数据的统计时区划分。
- 用户仪表盘显示本人今日使用记录中的流量。使用记录页面显示当前筛选范围的流量。四个字节数复用现有聚合查询；无测量的历史数据保持未知，混合范围只累加已测量的部分。
- 管理员与用户使用记录增加 RPM/TPM 卡片，和仪表盘共用组件。数值为最近 5 分钟请求数、输入加输出 Token 数分别除以 5 的整数值，TPM 不含缓存 Token。用户、账号、API Key、分组、模型等筛选生效，日期筛选不影响此实时窗口；刷新时随其他卡片更新。
- 新增卡片不新增表、列、索引或写入。流量复用原范围扫描，RPM/TPM 仅增加最近 5 分钟范围读取，管理员统计继续复用 30 秒缓存。

## 计数范围

四个方向均以 sub2api 为观察点：客户端接收、客户端发送、上游接收、上游发送。单位按 1000 换算为 KB/MB/GB。

- 客户端侧在业务网关入口统计首次读取的 HTTP 正文和写出的响应正文；SSE 按写出的事件正文累计。缓存中的本地重读不重复计算。
- 上游侧在统一 HTTP 传输层统计。发送量为请求压缩后的正文，接收量为应用读取的正文（可能已解压），包含实际发送的重试、失败响应和中断前已读写的部分。使用这条传输链的账号测试、后台任务也会计入账号汇总。
- WebSocket 按应用读写的消息 payload 统计，包括二进制和 JSON。请求快照在计费任务入队前冻结，连续轮次分开记账；透传终帧写出后才冻结该轮，预读的下一轮请求不会混入上一轮。池化上游连接按每次租用重新绑定请求。
- 插件通道统计主程序与插件之间交换的正文。插件内部发生的重试、压缩及额外请求不在主程序可观测范围内。
- 账号汇总只归集上游侧。一次请求重试多个账号时，各账号分别累计实际传输量，使用记录中的上游流量则为该次请求的合计。
- 请求流量只附在原本就会生成的使用记录上。未生成使用记录的失败请求仍可计入账号汇总，因此两者不保证相等。
- 不包含 HTTP/TLS 协议头、WebSocket 控制帧、静态资源、未经过网关的请求以及直连上游的媒体流量，不能替代 VPS 网络账单。

## 存储和恢复

账号汇总继续使用迁移 `253_traffic_statistics.sql` 创建的 `traffic_*` 表，读取 `traffic_daily` 中当前月、指定账号的数据。日期按首次启用采集时保存的系统时区划分，后续修改系统时区不会重分桶。采集开始当天及当月仅包含启用后的部分，列提示中显示采集开始时间和时区。

请求流量通过迁移 `254_usage_log_traffic.sql` 在原有 `usage_logs` 行末尾添加四个可空 `BIGINT`：

```text
client_received_bytes    client_sent_bytes
upstream_received_bytes  upstream_sent_bytes
```

四个非空值的净字段大小为 32 字节/条（100 万条约 32 MB）；实际磁盘增量还受行对齐、页面和 WAL 影响。没有新增请求流量表、索引、正文存储、逐流式片段写入或额外 UPDATE。迁移无默认值、无历史回填、无需要验证全表的 CHECK 约束；仍需短暂取得表锁。

四个数字随原有使用记录一次写入，随记录清理一同删除。账号每日汇总独立保留，删除账号或清理使用记录不会清掉汇总历史。

读写路径只更新内存，每 15 秒批量保存一次账号汇总快照；使用记录则按原有计费写入流程保存请求流量。每次进程启动使用独立 UUID，多实例汇总数据相加，数据库通过单调绝对值 upsert 避免提交后断线重试造成双计。账号列显示的是最近保存的汇总；开启账号列表自动刷新时，显示延迟还包含刷新间隔。

正常关闭在关闭数据库前保存最后一批汇总。强制终止、掉电或数据库持续不可用可能丢失未保存的部分，无法事后重建。实例心跳超过 45 秒未更新且未正常关闭时，账号列提示数据可能不完整；异常退出的旧实例也会保留该提示。查询失败提示加载失败，不把失败当作零流量。

## 接口与验证

账号列使用 `POST /api/v1/admin/accounts/traffic/batch`，正文为 `{"account_ids":[1,2]}`，限制 1–1000 个正整数。返回采集元数据，以及以账号 ID 为键的 `today_bytes`、`month_bytes`。沿用管理员认证；未给受限管理密钥开放此新增接口，避免绕过其账户范围限制。

后端单包串行执行，避免在机械盘上并发链接大型测试：

```sh
GOMAXPROCS=2 go test -C backend -p 1 ./internal/pkg/traffic -race
GOMAXPROCS=2 go test -C backend -p 1 -tags unit ./internal/handler ./internal/handler/dto -run 'Traffic|UsageTaskFreezes|GatewayUsageKeepsModelAfterGinContextReuse'
GOMAXPROCS=2 go test -C backend -p 1 -tags unit ./internal/service -run 'PassthroughLifecycle|OpenAIWSPassthroughTraffic|OpenAIWSConnPool_'
GOMAXPROCS=2 go test -C backend -p 1 -tags unit ./internal/repository -run 'Traffic|UsageLogStaticInsertShape|PrepareUsageLogInsert|BuildUsageLogBatch'
```

PostgreSQL 测试通过 `TRAFFIC_TEST_DSN` 显式指定隔离测试库，每次创建独立临时 schema。覆盖重复迁移、历史 NULL、四种 INSERT、实际 scanner、重试幂等、64 位计数、零值、索引数量及账号批量汇总。未提供 DSN 时跳过数据库测试。

前端回归位于 `frontend/src/views/admin/__tests__/AccountsView.traffic.spec.ts` 和 `frontend/src/components/common/__tests__/RequestTrafficCell.spec.ts`，覆盖批量加载、列显隐、分页旧响应、自动刷新、卸载取消、失败提示以及空值与零值的区别。
