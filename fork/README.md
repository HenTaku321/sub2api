# Sub2API：Codex 请求头透传版

这是 [HenTaku321/sub2api](https://github.com/HenTaku321/sub2api) 的维护说明，上游为 [Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api)。保留上游 LGPL-3.0 许可证。

## 修改内容

- 普通 OpenAI HTTP 转发保留 `Accept`、`session-id`、`thread-id`、`x-client-request-id` 的原始值。
- 自动透传分支同样保留这三个 ID 头；该分支原本已有 `Accept`。
- `/responses/compact` 仍使用 `Accept: application/json`。
- 适用于共用的 OpenAI HTTP 转发路径，不仅限于某个账号。没有更改请求体处理、模型映射或账户设置。
- 本 fork 构建的程序使用 `HenTaku321/sub2api` 作为后台检查更新和回滚的 Release 来源，避免安装官方包覆盖补丁。

## 获取和更新

下载 [最新 Release](https://github.com/HenTaku321/sub2api/releases/latest) 中的 Linux amd64 安装包与 `checksums.txt`，以 `sha256sum -c checksums.txt` 验证。

首次安装 fork 构建后，后续上游正式版本可以在 Sub2API 后台检查更新并安装。安装前备份现有二进制，替换后重启服务。

当前服务器此前手动部署的 `0.2.27+codexheaders.1` 只包含请求头补丁，尚未切换更新源；需要首次安装本仓库发布包才能切换。创建仓库和自动发布不会自动更新服务器。

## 自动同步规则

默认分支为 `stable`，由最新已验证的上游正式版和本仓库补丁组成；保留的 `main` 是创建 fork 时的上游快照，不是部署分支。

同步推送使用仅限本仓库的 deploy key（`FORK_SYNC_SSH_KEY`），以支持上游工作流文件随版本一并更新；发布使用内置 `GITHUB_TOKEN`，不保存个人访问令牌。

GitHub Actions 的 [Sync stable upstream and release](https://github.com/HenTaku321/sub2api/actions/workflows/fork-release.yml) 每 6 小时检查一次上游正式 Release，也可手动 Run workflow。

流程依次执行：

1. 查询上游最新正式 Release，跳过预发布，校验标签及提交是否向前推进。
2. 在工作区试合并上游发布提交，保留 fork 修改。
3. 验证请求头转发、更新相关回归测试，并构建完整管理 UI 和后端。
4. 检查通过后以普通非强制推送更新 `stable`；并发编辑导致推送失败时停止。
5. 上传完整安装包与校验文件到草稿 Release，再正式发布。

合并冲突、测试失败或构建失败时，不推送候选合并。错误保留在 Actions 运行记录和摘要中。若发布阶段失败，已验证源码可能已经推送，草稿不会成为正式 Release；修复后重跑工作流可继续上传。

这里的自动合并不是按文件“自动选上游/选本地”，没有使用 `ours` / `theirs`。不冲突但语义改变的情况由回归测试尽可能检出，仍需关注上游版本说明。

[GitHub 定时工作流规则](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#schedule)说明，公共仓库连续 60 天没有活动后可能暂停定时工作流；遇到这种情况在 Actions 中重新启用并手动运行。定时任务也可能延迟。

## 冲突处理

查看失败日志中的冲突文件，在 `stable` 上合入对应上游 tag，修复并运行测试；将 `fork/upstream.json` 更新为准确 tag 和 commit，然后推送，再手动运行工作流。不要使用 GitHub 的 Discard commits 覆盖 fork 补丁。

`fork/config.json` 的 `patch_revision` 默认为 `0`，发布使用不带后缀的三段版本号。fork 独立更新时，先递增 `backend/cmd/server/VERSION`、提交并推送 `stable`，再手动运行同步工作流。没有上游变更时按该版本发布；有上游新版本时，若上游版本号更大则采用上游版本号，否则递增当前 fork 的补丁版本，避免重用已经发布的标签。只有 `VERSION` 的合并冲突会按计划版本解决，其他冲突仍然中止。正整数 `patch_revision` 仍可用于兼容旧的 `v<上游版本>-codexheaders.<修订号>` 命名。

每次独立更新的发布说明放在 `fork/releases/v<版本号>.md`，构建时会附加到 Release。

当前更新逻辑只比较三段数字，因此从 `v0.2.27-codexheaders.1` 切换到 `v0.2.27` 不会提示升级，需要手动安装；后续数字版本递增时正常提示更新。

## 本地验证与构建

```sh
python3 -B -m unittest discover -s fork -p 'test_*.py' -v
cd backend
go test ./internal/service -run 'TestOpenAICodexPreservedHeaders|TestOpenAIBuildUpstreamRequest|Test.*Update|Test.*Rollback|Test.*Version' -count=1 -timeout=10m
```

前端使用锁文件中的依赖和 pnpm 9，后端 Go 版本以 `backend/go.mod` 为准。构建命令见 `.github/workflows/fork-release.yml` 和 `fork/build-release.sh`。

源码和构建版本一一对应；安装包内带许可证，完整源码由 Release 标签提供。
