# Dubias 离线评分数据

来源为 `Ikaleio/dubias` 的 `dbd87fdc57e20a7f4409e54f24009154968ee680`，许可见 `LICENSE`。
Go SDK v0.2.2 的本地加载器仅使用参考库的构建时间和 5 个模型属性。更新时将检出的仓库路径赋给 `src`，在此目录执行以下命令。

```sh
cp "$src/LICENSE" .
jq '{built_at,models:[.models[]|{id,display_name,family,family_name,response_count}]}' "$src/data/unified_bank.json" > unified_bank.json
zstd -19 -q -c "$src/data/shared_detector.bin" > shared_detector.bin.zst
go test -tags unit ../../service -run Fingerprint
```

原始 `shared_detector.bin` 的 SHA-256 为 `0dd5c242c23eeda1b936e200faaf665e54fca95e2787065127c005e6dd346236`。
进程首次使用时需要可写的临时目录，加载结束即清理。SDK 后续调用共用内存中的只读检测器。
