# 1token_magpie 构建与开发文档

本文档面向本地开发者、CI 维护者以及使用 Codex / Claude Code 等 AI 编程代理开发本仓库的场景，涵盖 **macOS / Linux / Windows** 桌面版、无头 CLI 版、**Xfriend 托管模型核心 (`cmd/xfriend-model-core`)** 的构建、测试与上游同步流程。

> Fork 特性与上游基线说明见 [FORK.md](../FORK.md)；代码规范与设计约束见 [code-standards.md](code-standards.md)、[LESSONS.md](../LESSONS.md) 和 [subsystems/README.md](subsystems/README.md)。

---

## 1. 产物总览

| 产物 | 入口 | 说明 |
| --- | --- | --- |
| 桌面 GUI 版 (`magpie` / `1token_magpie`) | `.` | 含菜单栏/托盘、本地窗口、网关、Web UI 及**原生 1token OAuth/登录门控**。macOS 与 Linux 依赖 cgo，Windows 无需 cgo。 |
| 无头 CLI 版 (`magpie`, `-tags nogui`) | `.` | 仅包含网关、CLI、TUI 与 Web 服务，纯 Go (`CGO_ENABLED=0`)，可任意跨平台交叉编译。**注意**：`nogui` 模式下原生 1token 登录路由为空桩，见下文第 3 节。 |
| Windows 控制台伴随启动器 (`*.com`) | `./internal/update/launcher` | Windows 下与 `.exe` 成对分发，用于终端同步执行命令行并回显输出；发布版通过 `comlauncher` tag 内嵌到 `.exe`。 |
| Xfriend 托管模型核心 (`xfriend-model-core`) | `./cmd/xfriend-model-core` | 供 Xfriend 宿主进程通过 stdio 协议嵌入的网关与插件核心，不导入 GUI/CLI。 |

---

## 2. 环境与依赖

### 2.1 通用要求

- **Go `1.26.8`**（严格对齐根目录 [go.mod](../go.mod) 中的 `go 1.26.8`）。
- 确保 `go` 已加入 `$PATH`：`Makefile` 及 `build/darwin/footprint-overlay.sh` 会直接调用 `go`。
- `make`（GNU Make）、`git`。

### 2.2 平台原生依赖

| 平台 | 构建桌面 GUI 所需依赖 | 是否需要 cgo |
| --- | --- | --- |
| **macOS** | Xcode Command Line Tools (`xcode-select --install`)；生成 `.icns` / `Assets.car` 时需完整 Xcode (`iconutil` / `xcrun actool`) | 是（仅本机编译） |
| **Linux** | Ubuntu 24.04 / Debian：`build-essential pkg-config libgtk-3-dev libwebkit2gtk-4.1-dev libayatana-appindicator3-dev librsvg2-dev` | 是（仅本机编译） |
| **Windows** | 无需 cgo（WebView2 走 Go COM 绑定），可在 Windows / macOS / Linux 上直接交叉编译；运行时需要系统已安装 Microsoft Edge WebView2 Runtime | 否（支持交叉编译） |

### 2.3 可选开发 / 测试工具

- **Node.js 22+ & Playwright (Chromium + WebKit)**：运行浏览器回归测试 `make test-ui`（详见 `internal/gui/tests/README.md`）。
- **Bun `1.4.2`**：运行依赖 OpenCode 插件宿主的测试（与 [.github/workflows/ci.yml](../.github/workflows/ci.yml) 一致）。
- **fswatch**：运行 `make dev` 时实现“窗口常驻、修改 Go 代码仅热重启后端”的开发体验。

---

## 3. Build Tags 与 Makefile 关键变量

[Makefile](../Makefile) 中的构建标签决定产物形态与体积：

| Tag / 变量 | 作用 | 注意事项 |
| --- | --- | --- |
| `production` | 生产模式（前端资源编译期嵌入二进制） | 正式构建默认开启；开发模式用 `dev`（从磁盘读取 `internal/gui/assets`） |
| `gtk3` | Linux 桌面版指定 GTK 3 + WebKitGTK 4.1 | `Makefile` 在 Linux 上自动追加，兼容 Ubuntu 22.04/24.04 及常见发行版（而非 Wails 默认的 GTK 4 / WebKitGTK 6） |
| `nogui` | 裁剪桌面 WebView 与托盘，构建无头 CLI | **Fork 注意**：`internal/gui/one_token_nogui.go` 将 `oneTokenRoutes` 置空，因此 `nogui` 二进制运行 `magpie web` 时 `/api/one-token/*` 路由不可用；需要原生 1token 登录门控时请构建桌面 GUI 版 |
| `packedassets` | 将前端静态资源打包为单个 `internal/gui/assets.zip` 嵌入，显著减小二进制体积 | 使用前必须先运行 `make assets-pack`（`assets.zip` 不入库） |
| `comlauncher` | Windows 发布版将 `internal/update/launcher-<arch>.com` 嵌入 `.exe`，启动时自动释放到同目录 | 构建 `.exe` 前必须先编译对应架构的 `internal/update/launcher-<arch>.com` |
| `conptypair` | Windows 发布版内嵌微软 ConPTY 兼容层（支持 Windows 10） | 使用前需先运行 `make conpty-pair`（需访问 nuget.org 并校验固定哈希） |
| `grpcnotrace` (`LEAN`) | 裁掉 sigstore Rekor v2 依赖引入的 gRPC `/debug` 模板反射链 | CLI 体积减少约 7.7 MB，由根目录 `lean_test.go` 守卫 |
| `VERSION` | 注入 `main.version`（默认取 `git describe`） | 可通过 `make build VERSION=0.1.5445+1token.20261203` 覆盖 |

---

## 4. 各平台构建指南

> 所有 `make` 命令必须在仓库根目录执行（或使用 `make -C /path/to/1token-magpie ...`）。

### 4.1 macOS 桌面版

```sh
# 1. 构建可执行文件 ./magpie（自动应用 macOS 12 最低版本和 footprint-overlay）
make build

# 2. 构建发布版菜单栏应用包 ./magpie.app（含 packedassets、Info.plist、图标资源）
make app

# 启动桌面应用
./magpie app
# 或打开应用包
open magpie.app
```

> 说明：`Makefile` 在 macOS 上会通过 `build/darwin/footprint-overlay.sh .overlay` 注入 Go runtime 的 `mem_darwin.go` 补丁，解决 macOS 27 下空闲堆页滞留在 Activity Monitor 内存占用中的问题。

### 4.2 Linux 桌面版（需本机编译）

在 Ubuntu 24.04 / Debian 上安装 GTK 3 与 WebKitGTK 4.1 开发包：

```sh
sudo apt-get update
sudo apt-get install -y \
  build-essential pkg-config \
  libgtk-3-dev libwebkit2gtk-4.1-dev \
  libayatana-appindicator3-dev librsvg2-dev
```

执行构建：

```sh
# 开发 / 日常构建（自动带入 -tags "production gtk3 grpcnotrace"）
make build
./magpie app

# 发布版构建（带 packedassets，产物输出到 dist/magpie-linux-<arch>）
make release-linux
```

> **重要**：Wails Linux 桌面壳使用 cgo 链接系统 GTK/WebKitGTK，**不支持**从 macOS/Windows 交叉编译 Linux GUI，必须在目标架构的 Linux 机器或容器内构建（参考 [.github/workflows/build.yml](../.github/workflows/build.yml) 的 `linux` job）。

### 4.3 Windows 桌面版（本机或 macOS/Linux 交叉编译）

Windows 桌面版使用 WebView2 COM 绑定，**无需 cgo**，可直接在 Windows、macOS 或 Linux 上交叉编译 `amd64` 和 `arm64`。

**方式 A：完整发布构建（推荐，含图标资源、packedassets、ConPTY、内置 `.com` 启动器）**

```sh
# 需要可访问 proxy.golang.org（go-winres）和 nuget.org（conpty-pair）
make release-windows VERSION=0.1.5445+1token.20261203
```

产物位于 `dist/magpie-windows-amd64.exe` 与 `dist/magpie-windows-arm64.exe`（首次运行或命令行调用时会自动在同目录维护对应的 `.com` 启动器）。

**方式 B：最小手动交叉编译（与 `.github/workflows/build.yml` 一致，不依赖 nuget）**

```sh
# 可选：生成 Windows 图标与 DPI 清单资源（需要 go-winres）
go run github.com/tc-hib/go-winres@v0.3.3 make \
  --in build/windows/winres.json --arch amd64 --out rsrc \
  --file-version 0.1.5445 --product-version 0.1.5445

mkdir -p dist

# 1. 先构建控制台启动器（务必加 -buildvcs=false 保证字节稳定）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \
  -trimpath -buildvcs=false -ldflags="-s -w" \
  -o internal/update/launcher-amd64.com ./internal/update/launcher

cp internal/update/launcher-amd64.com dist/magpie-windows-amd64.com

# 2. 构建 GUI 主程序（-H windowsgui 隐藏控制台黑框，comlauncher 嵌入 launcher-amd64.com）
CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \
  -tags production,comlauncher,grpcnotrace -trimpath -buildvcs=false \
  -ldflags="-s -w -H windowsgui -X main.version=0.1.5445+1token.20261203" \
  -o dist/magpie-windows-amd64.exe .

# 3. 清理临时生成的非入库文件
rm -f rsrc_windows_*.syso internal/update/launcher-*.com
```

> 品牌打包时请将 `.exe` 与 `.com` **同目录成对重命名**为 `1token_magpie.exe` 和 `1token_magpie.com`。

### 4.4 无头 CLI 版（`nogui`）与多平台交叉编译

```sh
# 当前平台无头 CLI（产物 ./magpie）
make cli

# 单独交叉编译某个平台（例如 Linux amd64 无头版）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
  -tags "nogui grpcnotrace" -trimpath -ldflags="-s -w" \
  -o dist/magpie-cli-linux-amd64 .

# 一次性构建全部 7 个目标平台的 CLI 发布包（含 assets-pack 与 conpty-pair）
# 目标：darwin/arm64, darwin/amd64, linux/amd64, linux/arm64, windows/amd64, windows/arm64, android/arm64
make release-cli
```

### 4.5 Xfriend 托管模型核心 (`cmd/xfriend-model-core`)

`cmd/xfriend-model-core` 不依赖 GUI，可纯 Go 编译：

```sh
# 当前平台构建
CGO_ENABLED=0 go build \
  -tags "nogui grpcnotrace" -trimpath -ldflags="-s -w" \
  -o dist/xfriend-model-core ./cmd/xfriend-model-core

# 交叉编译示例（Linux amd64 / Windows amd64）
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
  -tags "nogui grpcnotrace" -trimpath -ldflags="-s -w" \
  -o dist/xfriend-model-core-linux-amd64 ./cmd/xfriend-model-core

CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build \
  -tags "nogui grpcnotrace" -trimpath -ldflags="-s -w" \
  -o dist/xfriend-model-core-windows-amd64.exe ./cmd/xfriend-model-core
```

### 4.6 清理构建产物

```sh
make clean
```

会清理 `magpie`、`magpie.exe`、`magpie.app`、`dist/`、`.overlay/`、`internal/gui/assets.zip`、`rsrc_windows_*.syso`、`internal/update/launcher-*.com` 与 `internal/conptypair/{amd64,arm64}`。

---

## 5. 本地开发调试

```sh
# 推荐：已安装 fswatch 时，窗口与托盘常驻，改 Go 自动编译并通过 USR2 平滑交接后端；
# 改 internal/gui/assets 自动热刷新界面。
make dev

# 无 fswatch 时的单进程开发模式（直接从磁盘加载 internal/gui/assets）
make dev-once
```

开发模式默认使用独立端口，不会与本机日常运行的 Magpie（`127.0.0.1:3425`）冲突：

- `DEV_ADDR=127.0.0.1:3426`（开发网关）
- `DEV_UI=127.0.0.1:3427`（开发 UI）
- `DEV_BACKEND=127.0.0.1:3428`（后端 API）
- `DEV_CONTROL=127.0.0.1:3429`（控制通道）

---

## 6. 测试与验证清单（开发者与 Codex Agent 必读）

> **铁律：禁止在真实 `HOME` 下跑测试**。部分测试会读写配置目录或探查 Agent 配置；执行 `go test` 时务必使用临时 `HOME`，同时显式固定 `GOPATH`、`GOMODCACHE`、`GOCACHE`，避免重复下载依赖和重建缓存。

### 6.1 隔离环境测试模板

```sh
TMP_HOME="$(mktemp -d)"
trap 'rm -rf "$TMP_HOME"' EXIT

HOME="$TMP_HOME" \
GOPATH="$(go env GOPATH)" \
GOMODCACHE="$(go env GOMODCACHE)" \
GOCACHE="$(go env GOCACHE)" \
  go test -count=1 -tags nogui ./pkg/modelcore ./pkg/modeltransfer ./internal/codexcat
```

### 6.2 提交前必跑检查

```sh
# 1. 格式检查（与 CI 一致）
bad=$(gofmt -l $(git ls-files '*.go'))
test -z "$bad" || { echo "未格式化文件: $bad"; exit 1; }

# 2. 跨平台编译与静态检查
go build -tags nogui ./...
go vet -tags nogui ./...
GOOS=linux go vet -tags nogui ./...
GOOS=windows go vet ./...
# 在 Linux 桌面环境上额外执行：
# go vet -tags gtk3 ./...

# 3. 仓库架构护栏（包级禁止 eager regexp.MustCompile，必须用 internal/lazyre；以及 lean_test）
HOME="$TMP_HOME" GOPATH="$(go env GOPATH)" GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" \
  go test -count=1 -tags nogui .

# 4. Fork CI 冒烟套件（9 个核心包，与 .github/workflows/ci.yml 同步）
HOME="$TMP_HOME" GOPATH="$(go env GOPATH)" GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" \
  go test -timeout 12m -count=1 -tags nogui \
    ./internal/appdir ./internal/settings ./internal/shortcut \
    ./internal/autostart ./internal/catalog ./internal/usage \
    ./internal/usageapi ./internal/redact ./internal/sessions

# 5. Fork 专属功能测试（1token / Xfriend modelcore / modeltransfer / harness-link / 前端脚本预算）
HOME="$TMP_HOME" GOPATH="$(go env GOPATH)" GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" \
  go test -count=1 -tags nogui ./pkg/modelcore ./pkg/modeltransfer ./internal/codexcat ./internal/harnesslink
HOME="$TMP_HOME" GOPATH="$(go env GOPATH)" GOMODCACHE="$(go env GOMODCACHE)" GOCACHE="$(go env GOCACHE)" \
  go test -count=1 -tags nogui \
    -run 'TestOneToken|TestModelTransfer|TestHarness|TestCoreScriptBudget' \
    ./internal/gui
```

> 说明：本 fork 禁用了上游更新源并将品牌重命名为 `1token_magpie`，因此上游 `internal/update` 与部分断言 `magpie` 原品牌名的测试默认不作为 fork CI 阻断项（详见 [.github/workflows/ci.yml](../.github/workflows/ci.yml)）。

### 6.3 浏览器 UI 回归测试（修改 `internal/gui/assets/` 时）

```sh
# 运行全部 Playwright 回归（Chromium + WebKit）
make test-ui

# 仅跑单个测试文件（示例）
node --test internal/gui/tests/model-transfer.test.cjs
node --test internal/gui/tests/harness-link.test.cjs
```

---

## 7. 同步上游 Magpie 规范

本仓库在 [FORK.md](../FORK.md) 中记录当前对齐的上游版本号与 commit SHA。因为上游仓库历史体积较大且本 fork 采用单父同步提交，推荐按以下流程合并上游更新：

1. 将本地上游仓库（如 `../magpie`）的 `main` 拉入临时引用：`git fetch --no-tags ../magpie main:refs/remotes/upstream/main`。
2. 以上次记录在 `FORK.md` 中的基线 SHA 作为 `--merge-base`，执行精确三方合并：
   ```sh
   git merge-tree --write-tree --merge-base=<LAST_UPSTREAM_SHA> HEAD upstream/main
   ```
3. 解决冲突时务必保留本 fork 的定制层：
   - 1token 品牌与图标、`internal/gui/one_token*.go`、`internal/gui/assets/plugins/one-token/`、`internal/update/update.go` 禁用上游更新；
   - Xfriend 托管核心（`cmd/xfriend-model-core/`、`pkg/modelcore/`、`internal/managedstate/`、`internal/provider/vertex.go` 内联凭证等）、模型转移（`pkg/modeltransfer/`）与桌面连接（`internal/harnesslink/`）；
   - 清理上游新增的仅上游定时 workflow（如 `channels.yml`、`docker-daily.yml`、`notes-mirror.yml`）。
4. 更新 `FORK.md` 与 `.github/workflows/build.yml` 中的上游版本/SHA。
5. 按第 6 节完成全套构建、护栏与冒烟测试后提交，并删除临时引用 `git update-ref -d refs/remotes/upstream/main`。

---

## 8. Linux 常见问题排查（含 Codex 导入模型）

1. **旧版 fork 生成的 `magpie-models.json` 在 Codex 0.165+ 报错**
   - 症状：Codex 启动或切模型报错 `missing field 'description'`，或模型列表加载失败。
   - 原因：合并前旧基线 `v0.1.2438` 写入的 `supported_reasoning_levels` 缺少 `description` 字段；升级到已合并 `v0.1.5445` 的版本后已修复（见 `internal/codexcat/codexcat.go` 中的 `#5024` 修复）。更新二进制后需在 Magpie 中重新应用一次 Codex 模型以重写 `~/.codex/magpie-models.json`。
2. **Linux 下 Magpie 无法读取 Codex 钥匙串登录态，触发强制切到 `model_catalog_json` 或提示凭据不可读**
   - 原因：`internal/provider/codex_store.go` 目前仅在 macOS 读取系统钥匙串（`codexKeychainHere = runtime.GOOS == "darwin"`），不读取 Linux Secret Service / GNOME Keyring / KWallet。
   - 解决：在 `~/.codex/config.toml` 顶层添加：
     ```toml
     cli_auth_credentials_store = "file"
     ```
     然后重新执行 `codex login`，让登录态落盘到 `~/.codex/auth.json`。
3. **切换/导入模型后 Codex 仍报旧配置错或看不到新模型**
   - 原因：Codex 0.156+ 后台常驻 `codex app-server --managed-daemon` 会缓存启动时的配置与模型目录，Linux 下桌面应用也不会像 macOS 那样自动重启。
   - 解决：执行 `codex app-server daemon restart`（或重启 Codex 进程）。
4. **Linux 开启代理后 Codex 请求本地网关报 `502 Bad Gateway`**
   - 原因：Codex 底层 `reqwest` 会把 `http://127.0.0.1:3425` 也转发给 `HTTP_PROXY`/`ALL_PROXY`，且 `NO_PROXY=localhost` 或 `127.*` 无法绕过 `127.0.0.1`（见 `internal/agent/codex_proxy.go`）。
   - 解决：在启动 Codex 的环境（或登录 shell 配置）中明确包含精确 IP：
     ```sh
     export NO_PROXY="127.0.0.1,localhost,::1${NO_PROXY:+,$NO_PROXY}"
     ```
5. **在 Linux 上用 `make cli` (`nogui`) 跑 `magpie web` 提示 1token 登录异常**
   - 原因：`nogui` 构建桩掉了 `oneTokenRoutes`。在有桌面环境的 Linux 上请使用 `make build`（`-tags "production gtk3 grpcnotrace"`）构建完整版本。
