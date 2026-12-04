# Link2Media

链接转直链服务。支持 B 站、抖音、小红书、YouTube、X/Twitter、微博、知乎、GitHub。

- 后端是单个 Go 二进制，前端 `web/` 无构建步骤。
- 下载代理自己处理跳转，每一跳都重新校验公网地址，防止公网 CDN 跳到内网。
- YouTube 用 yt-dlp 独立二进制，镜像内置 deno 作 JS 运行时。
- 抖音视频走无签名直连接口，图文笔记从页面提取图片；不依赖 yt-dlp。
- 镜像内置 ffmpeg，YouTube 高分视频在服务端合并音轨后提供在线播放。
- B 站画质按高到低逐档降级，不会跳过 4K 档。

## 启动

需要 Go 1.27。仓库不含 yt-dlp 二进制，先下载对应平台的独立文件：

```bash
mkdir -p bin
curl -fL -o bin/yt-dlp.exe https://gh-proxy.com/https://github.com/yt-dlp/yt-dlp/releases/download/2026.11.23/yt-dlp.exe
sha256sum bin/yt-dlp.exe
```

Linux 换成 `yt-dlp_linux`。对应的官方 sha256：

- `yt-dlp.exe`：`622ed48023cac1daa52a3bf3a6ac38f03514de214b5f0fa069389fd0f6d17e5c`
- `yt-dlp_linux`：`249ddb058234276bc449b9cd9492aad9f133bda5923c61a9e39983ae114ef17d`

然后启动：

```bash
cp .env.example .env
go run .
```

打开 `http://127.0.0.1:8090`。

程序会自动找 `bin/yt-dlp.exe`（Windows）或 `bin/yt-dlp_linux`（Linux）。也可以手动指定：

```env
YTDLP_BIN=D:/test/link2media-go/bin/yt-dlp.exe
```

更新 yt-dlp 版本时改 Dockerfile 里的 `YTDLP_VERSION` 和 `YTDLP_SHA256`，同时更新上面的下载链接和校验值。

构建二进制：

```bash
go build -o link2media.exe .
```

## Docker

```bash
docker compose up -d --build
docker compose logs -f
```

容器运行时是 `debian:12-slim` + Go 二进制 + `/app/yt-dlp`，镜像自带 deno、ffmpeg 和 `--health` 健康检查。镜像里不需要 Python 环境。

## 后台管理

设置 `ADMIN_PASSWORD` 后访问 `/admin`。服务启动时日志会打印「管理后台：已启用 / 未启用」，不用登进去猜。

```env
ADMIN_PASSWORD=换个强密码
ADMIN_SESSION_SECRET=随机字符串
```

**密码放在哪里，取决于怎么启动：**

- 直接跑二进制：`.env` 要放在启动目录，或者和可执行文件同一层。两个位置都会找。
- 跑 Docker：`.env` 放在 `docker-compose.yml` 旁边，Compose 会自动把 `${ADMIN_PASSWORD}` 传进容器（compose 文件里已经接好了）。只写 `.env` 而不在 `environment` 里传，容器是读不到的。

改完配置要重启服务才生效。判断有没有读到，最省事的办法是 `curl 服务地址/api/config`，返回里的 `admin_enabled` 就是答案。

后台可以改平台启用、解析限额、出站代理、站点 Cookie、签名密钥、自定义代码。保存后写入 `data/admin-config.json`，立即生效，重启后保留。容器版把当前目录的 `data` 挂到 `/app/data`，配置存在 compose 文件同目录，重建容器不会丢。

「合并视频」面板显示服务端缓存的 mp4 数量和总大小，可以一键清理释放磁盘。合并文件存在 `data/merged/`。开启「自动清理」后每 10 分钟检查一次，删除 24 小时前的文件；开关默认开启，配置存在 `MERGE_AUTO_CLEAN`。

配置优先级：进程环境变量 > `data/admin-config.json` > `.env` > 默认值。用 Docker 注入的环境变量不会被后台覆盖。Cookie 和签名密钥在页面里不回显明文，留空表示保持不变。

YouTube 遇到「Sign in to confirm you're not a bot」时，说明代理出口被判定为机器人。换一个干净的出口，或者在后台「站点 Cookie → YouTube」填浏览器里的 Cookie 字符串（形如 `NAME=value; NAME2=value2`）。服务端会自动转成 yt-dlp 需要的格式，写到 `data/youtube-cookies.txt`。

也可以手动导出 Netscape 格式的 cookies.txt 放进挂载卷，在「YouTube cookies 文件路径」填路径。字符串优先于文件路径。容器内没有浏览器，不能用 `--cookies-from-browser`。

`ADMIN_SESSION_SECRET` 留空时每次启动随机生成，重启后要重新登录。

.env 解析容错：带 BOM、CRLF、`export` 前缀、值两侧加引号都能正确读。

## 界面主题

后台左下角有三档主题：跟随系统、浅色、深色。默认深色。选择立即保存到服务端，前台和后台一起生效；也缓存在浏览器里，避免刷新时闪白。配置键为 `THEME`。

页面在加载样式前就读取了主题设置，所以不会出现先白后黑的闪烁。

## 自定义代码

配置路径：后台 → 自定义代码。

| 字段 | 写入位置 | 典型内容 |
| --- | --- | --- |
| 头部代码 | 首页 `</head>` 前 | 统计、广告等第三方脚本 |
| 底部代码 | 首页 `</body>` 前 | 广告位、客服组件、统计脚本 |

- 生效：保存后刷新首页即可验证，无需重启。响应带 `no-cache`，不会命中旧代码缓存。
- 范围：仅首页 `/`（`web/index.html`）。`/admin` 与 `/static/` 不写入。
- 留空：不写入。
- 容错：找不到闭合标签时原样返回，不做错位插入。
- 存储：`data/admin-config.json` 的 `HEAD_CODE` / `BODY_CODE`，也可用同名环境变量提供初始值（单行）。
- 风险：内容按原文在访客浏览器执行，仅使用可信来源。

## 测试

```bash
go test ./...
```

测试覆盖提链、签名、限额、平台识别、SSRF 跳转、画质回退、HTTP 接口、后台登录、配置热更新和 .env 解析。

## 接口

- `GET /api/config`：平台清单和限额。
- `POST /api/parse`：解析链接，返回 `items` 和可合并档位 `merge_heights`。
- `GET /api/download`：带签名的下载代理。
- `POST /api/merge`：提交服务端合并任务，传 `url` 和 `height`。
- `GET /api/merge/status?id=`：查询合并进度。
- `GET /api/merge/file?id=...&expires=...&sign=...`：播放或下载合并后的 mp4。

后台接口需要登录：`GET /api/admin/merge/stats`、`POST /api/admin/merge/purge`。

失败返回 `success: false` 加 `code`、`message`、`hint`。

## 配置

环境变量优先，`.env` 只补没设置的项。主要变量：

| 变量 | 默认 | 说明 |
|---|---|---|
| `PORT` | 8090 | 监听端口 |
| `MAX_SIZE_MB` | 0 | 单文件上限，0 不限 |
| `MAX_DURATION_SEC` | 0 | 时长上限，0 不限 |
| `MAX_HEIGHT` | 2160 | 清晰度上限，0 不限 |
| `MAX_IMAGES` | 0 | 图集张数，0 不限 |
| `PROXY` | 空 | 出网代理，支持 http / socks5 |
| `SIGN_SECRET` | 随机 | 下载签名密钥 |
| `YTDLP_BIN` | `bin/` 下的独立二进制 | yt-dlp 可执行文件路径 |
| `INSECURE_TLS` | 0 | 仅在私有 CA 环境开启 |
| `TRUST_SYSTEM_PROXY` | 0 | 继承系统代理变量 |
| `ADMIN_PASSWORD` | 空 | 后台密码，留空则关闭后台 |
| `ADMIN_SESSION_SECRET` | 随机 | 后台会话签名密钥 |

Cookie 和密钥只留在后端。`/api/config` 不返回任何凭据。

## 已知限制

- YouTube 依赖 yt-dlp 独立二进制，内部自带 Python 运行时；本机不需要装 Python。
- 抖音走公开接口，私密、地区限制或已删除的作品解析不了。视频直链有效期约 1-2 小时，过期重新解析。图文笔记依赖页面里的图片地址，页面不给数据时无法提取。
- 自动合并最高档会下载完整视频和音轨，占用服务器流量和磁盘。InstaBox 免费档每月 100GB 出站，注意用量。
- 没有鉴权和限流。公开部署要在前面加反向代理。
- 仓库没有 LICENSE，二次分发前先确认授权。
