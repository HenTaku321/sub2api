#!/usr/bin/env bash
set -euo pipefail
: "${VERSION:?}" "${SOURCE_SHA:?}" "${UPSTREAM_TAG:?}"
release_dir="$PWD/fork-dist"
mkdir -p "$release_dir/package"
build_date=$(date -u +%Y-%m-%dT%H:%M:%SZ)
(
  cd backend
  CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -tags embed -trimpath \
    -ldflags="-s -w -X main.Version=$VERSION -X main.Commit=$SOURCE_SHA -X main.Date=$build_date -X main.BuildType=release" \
    -o "$release_dir/package/sub2api" ./cmd/server
)
"$release_dir/package/sub2api" --version
cp LICENSE fork/README.md "$release_dir/package/"
archive="sub2api_${VERSION}_linux_amd64.tar.gz"
tar -czf "$release_dir/$archive" -C "$release_dir/package" sub2api LICENSE README.md
(cd "$release_dir" && sha256sum "$archive" > checksums.txt)
cat > "$release_dir/notes.md" <<EOF
基于上游正式版 [$UPSTREAM_TAG](https://github.com/Wei-Shaw/sub2api/releases/tag/$UPSTREAM_TAG)。

保留 Codex 的 Accept、session-id、thread-id、x-client-request-id；compact 仍使用 application/json。
后台更新源为 HenTaku321/sub2api，后续升级继续保留补丁。

- 平台：Linux amd64（与你的服务器一致）
- 构建源码：$SOURCE_SHA
- 安装包及 checksums.txt 随 Release 提供。
- 源码合并、请求头回归测试和完整前后端构建通过后才发布。
- 不会自动部署到服务器。
EOF

if [[ -f "fork/releases/v${VERSION}.md" ]]; then
  printf '\n' >> "$release_dir/notes.md"
  cat "fork/releases/v${VERSION}.md" >> "$release_dir/notes.md"
fi
