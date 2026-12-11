# Fork 维护约定

本仓库为 `Wei-Shaw/sub2api` 的 fork（`HenTaku321/sub2api`），默认发布分支为 `stable`。

## 四段版本号机制（Fork 版本规范）

为了保持版本号与上游同步，同时支持本仓库独立发布并被内置更新器自动识别，本项目采用 **4 段版本号** `MAJOR.MINOR.PATCH.FORK`（对应 tag 为 `vMAJOR.MINOR.PATCH.FORK`）：

- **同步上游正式版**：直接使用上游 3 段版本号 `v<上游版本>`（等价于第 4 段为 `0`，如 `v0.2.28`）。当前已同步的上游版本记录在 `fork/upstream.json`。
- **本仓库独立发布**：在当前上游版本号后递增第 4 段修订号，如 `0.2.28.1` → `0.2.28.2` → `0.2.28.3`，不要擅自递增第 3 段（避免超前上游版本号导致后续合并撞车）。
- **上游发布新版本时**：当上游新版本（如 `v0.2.29`）高于当前 4 段版本（`0.2.28.x`）时，自动切回上游的 3 段版本号 `v0.2.29`（因为 `0.2.29.0 > 0.2.28.x`）。

### 相关实现位置

- `backend/cmd/server/VERSION`：记录当前版本号（不带 `v` 前缀，如 `0.2.28.2`）；提交并打对应的 `v<VERSION>` tag 才会通过 Release 校验。
- `backend/internal/service/update_service.go`：`parseVersion` / `compareVersions` 支持 4 段数字比较（缺第 4 段按 `0` 处理）。
- `fork/sync_release.py`：上游自动同步脚本，支持 3 段与 4 段 `VERSION`，且在上游版本号更新时自动回归上游版本号。
- `.github/release-tools/release_matrix.py`：`VERSION_RE` 允许 4 段版本号用于 GitHub Actions 构建与发布。

### 发布步骤

1. 更新 `backend/cmd/server/VERSION` 为目标版本号（基于当前 `fork/upstream.json` 的上游版本递增第 4 段）。
2. 提交改动到 `stable` 分支，并对该提交创建同名 tag `v<VERSION>`。
3. 推送 `origin stable` 与 `v<VERSION>` 触发 GitHub Actions 发布构建。
