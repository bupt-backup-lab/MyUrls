# 全栈订阅转换与短链接部署、维护与迁移指南

本文档适用于 `MyUrls`（`feat/ghcr-sqlite-cors` 分支）与 `sub-web`（`feat/ghcr-static` 分支）配合 `subconverter` 的全栈容器化部署，涵盖**使用、架构、CORS、升级、备份与迁移**全流程。所有可变参数均通过 `docker-compose` 的 `environment:` 直接配置，无需额外维护 `.env` 文件。

---

## 一、本方案核心特性与仓库改动

### 1. `MyUrls`（分支：`feat/ghcr-sqlite-cors`）
- **内置可配置跨域**：新增 `MYURLS_CORS_ALLOW_ORIGIN`（默认 `*`，设 `none` 可关闭），自动处理 `OPTIONS` 预检请求（返回 `204`）。
- **SQLite 持久化 + 内存缓存**：内置纯 Go SQLite 存储，单机使用无需部署 Redis；支持可选内存解析缓存（`MYURLS_STORAGE_CACHE_ENABLED=true`）。
- **GHCR 多架构镜像**：推送自动运行 `go test -race ./...`，通过后构建 `linux/amd64` 与 `linux/arm64` 镜像并推送至 `ghcr.io/bupt-backup-lab/myurls`（分支标签 `:feat-ghcr-sqlite-cors`，合并 `master` 后为 `:latest`）。

### 2. `sub-web`（分支：`feat/ghcr-static`）
- **全环境变量驱动**：包括 `VITE_REMOTE_CONFIGS` 在内的全部可变配置均可在容器启动时动态注入 `/usr/share/nginx/html/config.js`，改配置无需重新编译镜像。
- **GHCR 多架构镜像 + 静态包**：同时产出 `linux/amd64` / `linux/arm64` 镜像（`ghcr.io/bupt-backup-lab/sub-web`）与纯静态压缩包 `sub-web-dist.tar.gz`（GitHub Actions Artifact：`sub-web-dist-tarball`）。

> **首次部署必看**：GitHub Actions 首次推送镜像后，请进入 GitHub 个人主页 **Packages**，将 `myurls` 与 `sub-web` 的可见性改为 **Public**，服务器即可无密码拉取镜像。

---

## 二、工作原理与网络拓扑

```text
[用户浏览器 / Clash 等客户端]
   │
   ├─ 1. 打开前端 https://subweb.example.com
   │     └─► 宿主机 Nginx / CF ──► subweb (:80) 返回静态页面 + 运行时 config.js
   │
   ├─ 2. 前端查询后端版本 & 拼接订阅 URL https://sub.example.com/sub?...
   │     └─► 宿主机 Nginx / CF ──► subconverter (:25500)
   │
   ├─ 3. 前端请求短链 POST https://s.example.com/short
   │     └─► 宿主机 Nginx / CF ──► myurls (:8080) ──► SQLite (/app/data/myurls.db)
   │                                （自动附带 CORS 头，返回 https://s.example.com/xxxxxx）
   └─ 4. 客户端访问短链 GET https://s.example.com/xxxxxx
         └─► myurls 返回 302 跳转至 https://sub.example.com/sub?... ──► subconverter 输出节点配置
```

**关键原则：**
- **域名规范**：子域名只能使用字母、数字和连字符 `-`，**禁止使用下划线 `_`**（否则 Cloudflare / 浏览器证书与代理客户端可能拒绝解析）。
- **协议一致**：对外站点统一用 `https://`；`VITE_SUBCONVERTER_DEFAULT_BACKEND` 与 `VITE_MYURLS_API` 由浏览器直接调用，必须填公网 `https://` 域名（不能填内网容器名）。
- **反代连接**：
  - 宿主机直接安装的 Nginx → 反代 `127.0.0.1:映射端口`。
  - 运行在同容器网络（如 `proxy-net`）内的 Nginx 或 Cloudflare Tunnel → 直接反代容器服务名（`http://subweb:80`、`http://subconverter:25500`、`http://myurls:8080`），容器无需映射宿主机端口。

---

## 三、完整部署方案（宿主机已有 Nginx 示例）

### 1. 宿主机统一数据目录
```text
/opt/sub-stack/
└── compose.yaml
/opt/myurls/
├── db/              # SQLite 数据库目录（必须持久化）
└── logs/            # 访问日志目录（自动 50MB x 10 轮转）
```

### 2. `compose.yaml`

> 分支合并到 `master` 前使用 `:feat-ghcr-sqlite-cors` / `:feat-ghcr-static`；合并到 `master` 后统一改为 `:latest`。  
> 如果你的反代也运行在 `proxy-net` 容器网络内或使用 Cloudflare Tunnel，删掉下面三个服务里的 `ports:` 段即可。

```yaml
networks:
  proxy-net:
    driver: bridge   # 若需接入已有外部网络（如反代容器所在网络），可改为 external: true

services:
  subconverter:
    image: ghcr.io/metacubex/subconverter:latest
    container_name: subconverter
    restart: always
    ports:
      - "127.0.0.1:25500:25500"
    networks:
      - proxy-net

  myurls:
    image: ghcr.io/bupt-backup-lab/myurls:feat-ghcr-sqlite-cors
    container_name: myurls
    restart: always
    environment:
      MYURLS_PORT: "8080"
      MYURLS_PROTO: "https"
      MYURLS_DOMAIN: "s.example.com"
      MYURLS_STORAGE_TYPE: "sqlite"
      MYURLS_STORAGE_SQLITE_FILE: "/app/data/myurls.db"
      MYURLS_STORAGE_CACHE_ENABLED: "true"
      MYURLS_STORAGE_CACHE_SIZE: "128"
      MYURLS_STORAGE_CACHE_TTL: "300"
      MYURLS_CORS_ALLOW_ORIGIN: "*"
    ports:
      - "127.0.0.1:8080:8080"
    volumes:
      - /opt/myurls/db:/app/data
      - /opt/myurls/logs:/app/logs
    networks:
      - proxy-net

  subweb:
    image: ghcr.io/bupt-backup-lab/sub-web:feat-ghcr-static
    container_name: subweb
    restart: always
    environment:
      VITE_SUBCONVERTER_DEFAULT_BACKEND: "https://sub.example.com"
      VITE_MYURLS_API: "https://s.example.com/short"
      VITE_CONFIG_UPLOAD_API: ""
      VITE_USE_STORAGE: "true"
      VITE_CACHE_TTL: "86400"
      # 可选：用 JSON 覆盖远程规则下拉列表（支持分组格式或扁平 [{label,value}] 数组）
      VITE_REMOTE_CONFIGS: '[{"label":"通用规则","options":[{"label":"ACL4SSR 默认","value":"https://raw.githubusercontent.com/ACL4SSR/ACL4SSR/master/Clash/config/ACL4SSR_Online.ini"}]}]'
    ports:
      - "127.0.0.1:8081:80"
    networks:
      - proxy-net
```

### 3. 宿主机 Nginx 配置（`/etc/nginx/conf.d/sub.conf`）

> 若主配置 `/etc/nginx/nginx.conf` 未包含 `conf.d/*.conf`（部分 Ubuntu/Debian 默认读取 `sites-enabled/`），请将文件放入 `sites-available/sub.conf` 并软链至 `sites-enabled/`。

```nginx
server {
    listen 80;
    server_name subweb.example.com;
    location / {
        proxy_pass http://127.0.0.1:8081;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}

server {
    listen 80;
    server_name sub.example.com;
    location / {
        proxy_pass http://127.0.0.1:25500;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}

server {
    listen 80;
    server_name s.example.com;
    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto $scheme;
    }
}
```

重载 Nginx：
```bash
nginx -t && systemctl reload nginx
```

---

## 四、环境变量速查表

### MyUrls 环境变量
| 变量名 | 默认值 | 说明 |
| :--- | :--- | :--- |
| `MYURLS_PORT` | `8080` | 监听端口 |
| `MYURLS_PROTO` | `https` | 生成短链的协议（`http` / `https`） |
| `MYURLS_DOMAIN` | `localhost:8080` | 生成短链的对外域名 |
| `MYURLS_STORAGE_TYPE` | `redis` | 存储类型：`sqlite` 或 `redis` |
| `MYURLS_STORAGE_SQLITE_FILE` | `./data/myurls.db` | SQLite 文件路径 |
| `MYURLS_STORAGE_CACHE_ENABLED` | `false` | 内存解析缓存开关 |
| `MYURLS_STORAGE_CACHE_SIZE` | `128` | 缓存条目上限 |
| `MYURLS_STORAGE_CACHE_TTL` | `300` | 缓存最长秒数 |
| `MYURLS_CORS_ALLOW_ORIGIN` | `*` | CORS 允许源；设为 `none` 关闭内置跨域 |
| `MYURLS_REDIS_CONN` / `MYURLS_REDIS_PASSWORD` | `localhost:6379` / `""` | 仅 `redis` 模式使用 |

### sub-web 环境变量
| 变量名 | 说明 |
| :--- | :--- |
| `VITE_SUBCONVERTER_DEFAULT_BACKEND` | 默认 `subconverter` 地址（自动补全 `/sub?`） |
| `VITE_MYURLS_API` | 短链接接口（末尾带 `/short`） |
| `VITE_REMOTE_CONFIGS` | 远程规则下拉菜单 JSON（分组数组或扁平 `[{label,value}]` 数组，留空则用内置默认） |
| `VITE_CONFIG_UPLOAD_API` | 配置文件上传接口（建议留空禁用第三方托管） |
| `VITE_USE_STORAGE` / `VITE_CACHE_TTL` | 浏览器表单本地缓存开关与秒数 |

---

## 五、日常使用与修改配置

1. **修改域名或远程规则**：直接编辑 `compose.yaml` 中的 `environment:`，执行：
   ```bash
   docker compose up -d
   # 若使用 podman-compose：podman-compose up -d
   ```
   `myurls` 与 `subweb` 重建容器后立即生效（若浏览器仍显示旧前端配置，强制刷新或清一次 `config.js` 缓存）。
2. **自定义远程规则 JSON 格式示例**：
   - 分组格式：`'[{"label":"我的规则","options":[{"label":"基础版","value":"https://example.com/basic.ini"}]}]'`
   - 扁平格式：`'[{"label":"基础版","value":"https://example.com/basic.ini"}]'`（自动归入 `Custom` 分组）

---

## 六、升级与版本更新

### 1. 拉取上游或自己新推送的镜像
```bash
docker compose pull && docker compose up -d
# 清理旧的悬空镜像（释放磁盘）
docker image prune -f
```
*(若使用 Podman，将 `docker` 替换为 `podman` / `podman-compose`)*

### 2. 修改源码后自动发布新镜像
1. 本地改完代码并推送到分支（或合并 PR 到 `master`）。
2. 在 GitHub 仓库的 **Actions** 页确认构建与测试全部通过。
3. 回到服务器执行 `pull && up -d` 即可完成升级，数据卷 `/opt/myurls/db` 不会受影响。

---

## 七、维护、备份与迁移

### 1. 从旧 Redis 迁移历史短链到 SQLite
若旧环境 Redis 中已有短链数据，在 `proxy-net`（或对应 Redis 所在容器网络）中运行一次迁移命令即可（保留剩余有效期，跳过已存在 key）：
```bash
docker run --rm --network proxy-net \
  -v /opt/myurls/db:/app/data \
  ghcr.io/bupt-backup-lab/myurls:feat-ghcr-sqlite-cors \
  sync-redis-to-sqlite -conn redis:6379 -sqlite-file /app/data/myurls.db
```

### 2. SQLite 安全备份与迁移到新 VPS
SQLite 使用 WAL 模式（目录下可能同时存在 `myurls.db`、`myurls.db-wal`、`myurls.db-shm`）：
1. **停止写入后再打包**（防止漏掉未合并的 `-wal` 日志）：
   ```bash
   docker compose stop myurls
   tar -czf myurls-backup-$(date +%F).tar.gz /opt/myurls/db /opt/sub-stack/compose.yaml /etc/nginx/conf.d/sub.conf
   docker compose start myurls
   ```
2. **在新服务器恢复**：解压到对应路径后直接 `docker compose up -d` 并重载 Nginx 即可（注意勿将 SQLite 目录挂载在 NFS 等网络文件系统上）。

### 3. 运行状态与日志排查
```bash
# 查看运行日志
docker logs -f --tail 100 myurls
docker logs -f --tail 100 subweb
docker logs -f --tail 100 subconverter

# 查看 MyUrls 访问日志（内置 50MB x 10 轮转）
tail -f /opt/myurls/logs/access.log
```

---

## 八、常见问题排查

| 现象 | 常见原因 | 解决方法 |
| :--- | :--- | :--- |
| 浏览器报 CORS 跨域失败 | `MyUrls` 和 Nginx/Cloudflare **同时**添加了 `Access-Control-Allow-Origin`，导致响应头重复 | 只保留一处：保持 `MYURLS_CORS_ALLOW_ORIGIN: "*"`，删掉 Nginx/CF 的跨域头；或设 `none` 交由 Nginx/CF |
| 无法拉取 `ghcr.io` 镜像 | GitHub Package 默认私有 | 到 GitHub Packages 页面将 `myurls`、`sub-web` 改为 **Public** |
| 生成的短链域名跳转异常 / 无法生成 | 域名带了 `_` 下划线，或 `MYURLS_PROTO` 与外部 `https` 不一致 | 改用纯字母/连字符域名，确保前后端全站统一 `https` |
| Cloudflare 报 521 / 重定向循环 | CF SSL 模式与源站端口不匹配 | 源站 Nginx 仅开 `80` 时，CF 回源选 Flexible（勿在 Nginx 强跳 HTTPS）；配了源站证书开 `443` 选 Full (strict)；用 CF Tunnel 选 Full |
| 修改 `VITE_REMOTE_CONFIGS` 后页面没变 | JSON 格式有误（回退到了默认）或浏览器缓存了 `config.js` | 检查 JSON 引号合法性并强制刷新页面（`Ctrl+F5`） |
