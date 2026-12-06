# 生产 Compose 与冷备恢复

## 开发

`task sync` 安装依赖、生成代码并在缺失时创建 `.env`。把 `.env` 中的 `DB_DSN` 改成已运行的共享 PostgreSQL 上分配给本项目的库及凭据。本机共享实例默认地址为 `localhost:5432`。也可按 `.env.example` 切换到文件型 SQLite。分别运行 `task dev:backend` 和 `task dev:web`。开发任务不启动或停止 PostgreSQL，也不创建数据库。

## 生产部署

先准备 Docker、Docker Compose 和 Task。首次部署生成独立密钥，可在生产目录用以下命令创建配置。`noclobber` 防止重运行时替换现有配置。

```bash
(
    set -C
    umask 077
    printf 'COMPOSE_PROJECT_NAME=zkit\nPOSTGRES_PASSWORD=%s\nJWT_SECRET=%s\n' \
        "$(openssl rand -hex 32)" "$(openssl rand -hex 32)" > .env.production
)
```

可选项见 `.env.production.example`。本机反代部署可用 `ZKIT_APP_BIND=127.0.0.1`；使用受信反代时配置 `TRUSTED_PROXIES`。PostgreSQL 只在 Compose 网络监听。备份部署配置和密钥，限制文件权限。运行 `task docker:up` 前确认 shell 未导出同名变量，Compose 优先使用 shell 环境。`task docker:down` 删除容器并保留卷。保持部署项目名不变，可用 `PROD_ENV_FILE` 指定独立配置文件。

生产默认禁用公开接口创建首位管理员。只启动数据库，通过离线命令创建管理员后再启动应用。以下命令适用于 Bash，密码应符合项目的密码策略。使用现有部署时先停应用，然后用 `admin recover --email <邮箱>` 重置管理员凭据。

```bash
compose() { docker compose -f docker-compose.yml --env-file .env.production "$@"; }
compose up -d --wait postgres
compose build app
read -rs -p '管理员密码: ' zkit_admin_password; printf '\n'
printf '%s\n' "$zkit_admin_password" | compose run --rm --no-deps -T app \
    admin bootstrap --email admin@example.com --name 管理员
unset zkit_admin_password
task docker:up
```

## 从旧 Compose 升级

- 保持原 Compose 项目名、`zkit_pgdata` 卷、数据库名和角色名。容器初始化变量只对空数据库卷生效。旧卷内的角色密码不会随着 `POSTGRES_PASSWORD` 改变。
- 旧部署若使用了公开默认密码，应立即在防火墙关闭旧端口。先停应用，使用旧 Compose 的 `exec postgres psql -U zerx -d zerxlab`，通过 `\password zerx` 轮换角色密码。把同一新密码写进 `.env.production`。数据库名或角色自定义时使用现有值。保留原 `JWT_SECRET`，否则现有令牌和本地媒体签名会失效。
- 在重建旧应用容器前导出上传。使用旧 Compose 配置取得容器 ID，并停止应用。从旧容器复制 `/home/nonroot/data/uploads`，检查复制结果。只有在确认旧部署没有上传时才跳过。已删除的旧容器无法通过新卷恢复原文件。

```bash
# 仍用旧版 Compose 配置时运行。
legacy_app=$(docker compose ps -q app)
docker compose stop app
legacy_uploads=$(mktemp -d)
docker cp "$legacy_app:/home/nonroot/data/uploads/." "$legacy_uploads/"
```

切到新 Compose 配置后执行以下步骤。示例用默认上传卷名，覆盖 `ZKIT_UPLOADS_VOLUME` 时同步替换命令中的卷名。目标卷必须为空。如果已迁移过，直接保留现有卷。确认文件可读前保留导出的目录。

```bash
compose() { docker compose -f docker-compose.yml --env-file .env.production "$@"; }
compose create --build app
# compose create 初始化卷权限，应用以 UID/GID 65532 写入。
set -o pipefail
tar -C "$legacy_uploads" -cf - . | docker run --rm -i --network none --user 65532:65532 \
    --mount type=volume,src=zkit_uploads,dst=/var/lib/postgresql/data \
    postgres:17-alpine sh -ec '
      cd /var/lib/postgresql/data
      test -z "$(ls -A)" || { echo "uploads volume is not empty" >&2; exit 1; }
      tar -xf -
    '
task docker:up
```

## 冷备

支持仓库提供的 Compose 结构，单应用实例、Compose 自带的 PostgreSQL 17 和 `local` 上传存储，且两卷均使用 Docker 默认 `local` 卷驱动。备份是 PostgreSQL 物理冷备，恢复需原镜像 ID、原 CPU 架构及能够运行该镜像的 Linux Docker 引擎。Python 需 3.9 或更新版本。外部数据库、MySQL、SQLite、S3/MinIO、多副本、外部表空间和自定义挂载需要各自的备份流程。

冻结发布和所有写入者。先停 app 并等待其退出，再停 postgres 并等待干净关库。备份工具检查服务退出状态、卷占用和 `pg_controldata`，用无网络容器只读归档两个卷。两个卷都应从关库到备份结束保持静止。`stop` 保留备份工具所需的容器和挂载信息。

```bash
compose() { docker compose -f docker-compose.yml --env-file .env.production "$@"; }
compose stop app
compose stop postgres
# 使用现有、受限目录作为父目录，最后一级须为新目录。
task ops:backup -- --project zkit /srv/backups/zkit-2026-12-06
compose start --wait
task ops:verify -- /srv/backups/zkit-2026-12-06
```

将 `manifest.json`、`postgres.tar`、`uploads.tar` 作为一组保存。清单记录两份归档的 SHA-256 及数据库镜像 ID 和 digest。建议将精确 PostgreSQL 镜像与应用发布版本一同保留。镜像已离线留存时可用 `docker image load` 导入。卷和密钥均含敏感信息，按生产数据的访问权限和加密要求保存。SHA-256 用于完整性校验，恢复只接受可信来源的归档。

## 恢复演练与切换

1. 取回匹配的应用版本、两份生产密钥和 PostgreSQL 镜像。用 `docker pull postgres@sha256:<清单中的 digest>` 或 `docker image load` 安装原镜像。保留原 `POSTGRES_USER`、`POSTGRES_DB` 和 `POSTGRES_PASSWORD`，卷中的角色及密码随物理备份恢复。
2. 执行校验和恢复。选择全新的 Compose 项目名。恢复只创建新卷，导入前校验两份归档，拒绝已存在的目标卷或项目。恢复完成时输出连接到复原卷所需的变量。

   ```bash
   task ops:verify -- /srv/backups/zkit-2026-12-06
   task ops:restore -- --target zkit-recovery /srv/backups/zkit-2026-12-06
   ```

3. 创建权限为 `0600` 的 `.env.production.recovery`。填入原配置、上一步输出的三项变量、原 `ZKIT_POSTGRES_IMAGE=postgres@sha256:…`，并设置 `ZKIT_APP_BIND=127.0.0.1` 和独立端口（如 `ZKIT_APP_PORT=18080`）。演练不要接入生产反向代理。若部署装有会对外写入的插件或计划任务，在与外部生产系统隔离的环境演练。

   ```bash
   task docker:up PROD_ENV_FILE=.env.production.recovery
   curl --fail http://127.0.0.1:18080/readyz
   ```

4. 登录并核对关键记录，读取同一已知上传，比较字节或哈希。确认后才切换流量。停演练实例用 `task docker:down PROD_ENV_FILE=.env.production.recovery`，调低恢复出的作业对外影响，并按留存计划处理复原卷。

独立 Ops CI 在原生 amd64 和 arm64 runner 内运行镜像的 `version` 和 `healthcheck`，并执行实际上传、重建、冷备和隔离恢复。它比对同一上传的字节及恢复后的数据库记录。纯文件校验可在无 Docker 服务的机器运行 `python3 -B -m unittest discover -s ops`。获准运行临时 PostgreSQL 的隔离测试机可执行同一验收。根据原生架构设置 `EXPECTED_ARCH=amd64` 或 `EXPECTED_ARCH=arm64`，确保装有 Docker Buildx、Compose、Python、curl、jq 和 OpenSSL。

```bash
EXPECTED_ARCH=arm64 bash ops/compose-acceptance.sh
```

测试绑定环回地址的 18080 端口。可用 `ZKIT_OPS_TEST_PORT` 指定其他空闲端口。
