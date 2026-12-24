# Dubias 参考库

主服务启动后在后台恢复缓存并立即检查更新，此后每 24 小时检查一次。先访问 `https://lm.ikale.io/data/`，失败时尝试 SDK 的备用镜像 `https://cdn.jsdmirror.com/npm/lmfpd-data@latest/`。只请求公开清单和检测器分块。评分在本地进行，更新不上传账号信息、提示词或回复。

只有清单的 `built_at` 晚于当前版本才下载分块。校验格式、压缩长度、解压后的 SHA-256、SDK 数据匹配和试评分后，新检测立即使用新库，已经开始的检测继续使用原版本。下载或校验失败时保留现有版本。日志以 `[Dubias]` 开头。

缓存文件为服务数据目录下的 `dubias/references.bin`，数据目录按 `DATA_DIR`、可写的 `/app/data`、当前目录依次选择。缓存通过同目录临时文件原子替换。写入失败时新版本在本进程内仍然有效。没有可用缓存或内置库更新时，使用内置库。加载时需要可写的临时目录，加载完成后即清理。

## 检查运行中的参考库

管理员可以在 `/admin/dubias` 查看当前进程生效的构建日期、来源、模型数量、上次检查结果和下次检查时间。内置日期只随程序发布变化。历史报告中的日期指该次检测实际使用的参考库，更新后仍然保留。

点击「立即检查更新」会提前触发后台检查。正在检查时重复点击会合并到同一轮。两个源均失败时继续使用现有参考库，1 小时后重试，成功后恢复 24 小时间隔。缓存写入失败时请检查数据目录权限。

## 手动重试失败的采样

在账号测试或 Dubias 的手动检测弹窗中，一轮结束后可在失败的采样旁点「重试此条」。每次只请求该条，沿用本轮的题目、前置对话和参考库，不会自动重试。只有 1～2 条有效采样时可显示参考排名，补齐 3 条有效采样后重新计算综合排名和概率。「重测全部」才会开始新一轮。

重试数据只保存在当前服务进程内，空闲 15 分钟后失效，最多保留 64 轮。多实例部署时，重试要回到同一实例。切换账号、模型或测试选项会重置弹窗。定时检测历史不保存重试数据。

## 手动更新编译时内置库

来源为 `Ikaleio/dubias` 的 `dbd87fdc57e20a7f4409e54f24009154968ee680`，许可见 `LICENSE`。
Go SDK v0.2.2 的本地加载器仅使用参考库的构建时间和 5 个模型属性。更新时将检出的仓库路径赋给 `src`，在此目录执行以下命令。

```sh
cp "$src/LICENSE" .
jq '{built_at,models:[.models[]|{id,display_name,family,family_name,response_count}]}' "$src/data/unified_bank.json" > unified_bank.json
zstd -19 -q -c "$src/data/shared_detector.bin" > shared_detector.bin.zst
go test -race .
go test -tags unit ../../service -run Fingerprint
```

原始 `shared_detector.bin` 的 SHA-256 为 `0dd5c242c23eeda1b936e200faaf665e54fca95e2787065127c005e6dd346236`。
默认测试不访问外网。执行 `DUBIAS_LIVE_TEST=1 go test -v -run TestOfficialBundle -count=1 .` 可额外验证线上数据源。
