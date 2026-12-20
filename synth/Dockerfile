# ============================================================
# Synth 纯 Go 静态镜像（构建上下文必须是仓库根）
#
# 默认 target（scratch，零 Node / 零 shell / 零包管理器，目标体积 ≤20MB）：
#   docker build -f synth/Dockerfile -t synth:pure-go .
#   docker run --rm synth:pure-go
#
# 可选 target（demo-bundle，distroless + 三个 demo 二进制，约 58MB，仅本地演示）：
#   docker build -f synth/Dockerfile --target demo-bundle -t synth:demo .
#   docker run --rm synth:demo /usr/local/bin/synth-multi-agent
#
# 设计约束（docs/项目评估与纯Go转型追赶计划.md §3.2 L2 / §3.3 Batch 3）：
#   - 零 Node / 零 npm / 零 TS SDK：原先的第二阶段前端 SDK 构建与 Node 运行时已整体删除，
#     构建上下文也不再携带多语言 SDK 与编辑器扩展（见 .dockerignore）；
#   - 默认镜像是 scratch：无 sh、bash、apk、wget，入口只能是二进制路径，因此
#     synth/demo/*.sh 这类脚本不进镜像（有无 shell 都无法执行）；
#   - CGO_ENABLED=0 + -trimpath + -ldflags="-s -w"：纯静态、无 libc 依赖、可复现。
# ============================================================

# ---- Stage 1: Go builder ----
# 基础镜像 pin 到精确补丁版（与 Dockerfile.prod 同款理由）：浮动 golang:1.26-alpine
# 无法保证拿到已修补工具链；go1.26.12 修复了 govulncheck 报出的可达标准库漏洞。
FROM golang:1.26.12-alpine AS go-builder

WORKDIR /build

# 忽略仓库根 go.work，严格按根 go.mod/go.sum 缓存层构建
ENV GOWORK=off

# 先拷依赖以利用层缓存
COPY go.mod go.sum ./
RUN go mod download

COPY . .

# 强制无 CGO（modernc.org/sqlite 为纯 Go 驱动），产出可直接跑在 scratch/distroless 上的静态二进制
ENV CGO_ENABLED=0

# 默认镜像只含基础示例
RUN go build -trimpath -ldflags="-s -w" -o /out/bin/synth-basic ./synth/ecosystem/examples/basic/

# ---- Stage 2: 其余 demo 二进制（仅 demo-bundle target 消费，默认构建不会执行本阶段）----
FROM go-builder AS demo-bins

RUN go build -trimpath -ldflags="-s -w" -o /out/bin/synth-with-tools ./synth/ecosystem/examples/with-tools/ \
 && go build -trimpath -ldflags="-s -w" -o /out/bin/synth-multi-agent ./synth/ecosystem/examples/multi-agent/

# ---- Stage 3: scratch 最小运行时文件系统 ----
# scratch 里没有任何目录，运行期也无法创建（无 shell），因此在这里预置：
#   /etc/passwd、/etc/group（UID/GID 65532 与 distroless :nonroot 对齐）
#   /etc/ssl/certs/ca-certificates.crt（LLM provider 等 HTTPS 出站必需）
#   /home/nonroot（可写的 HOME）、/tmp
FROM go-builder AS rootfs

RUN mkdir -p /rootfs/etc/ssl/certs /rootfs/home/nonroot /rootfs/tmp \
 && printf 'nonroot:x:65532:65532:nonroot:/home/nonroot:/sbin/nologin\n' > /rootfs/etc/passwd \
 && printf 'nonroot:x:65532:\n' > /rootfs/etc/group \
 && cp /etc/ssl/certs/ca-certificates.crt /rootfs/etc/ssl/certs/ca-certificates.crt \
 && chown 65532:65532 /rootfs/home/nonroot /rootfs/tmp \
 && chmod 1777 /rootfs/tmp

# ---- Stage 4: demo-bundle（可选，distroless + 三个 demo 二进制）----
# distroless static 自带 CA 证书、tzdata、/etc/passwd 与 nonroot 用户（uid 65532），
# 无 shell / 无包管理器 / 无 Node。三个 demo 二进制各约 18.6–19.2 MB，合计约 56 MB。
FROM gcr.io/distroless/static-debian12:nonroot AS demo-bundle

COPY --from=go-builder /out/bin/synth-basic /usr/local/bin/synth-basic
COPY --from=demo-bins /out/bin/synth-with-tools /usr/local/bin/synth-with-tools
COPY --from=demo-bins /out/bin/synth-multi-agent /usr/local/bin/synth-multi-agent

USER nonroot:nonroot

WORKDIR /home/nonroot

# 用 CMD 而非 ENTRYPOINT：distroless 无 shell，保留 `docker run <img> <binary>` 直接换示例的能力
CMD ["/usr/local/bin/synth-basic"]

# ---- Stage 5: 默认运行时 target（scratch，单二进制）----
# 无 HEALTHCHECK：scratch 不含 wget/curl/pgrep/sh，任何探针命令都无法执行；
# 需要探活时由编排层（K8s probe / compose healthcheck）或上游负载均衡负责。
FROM scratch AS runtime

COPY --from=rootfs /rootfs/ /
COPY --from=go-builder /out/bin/synth-basic /usr/local/bin/synth-basic

USER 65532:65532

ENV HOME=/home/nonroot

ENTRYPOINT ["/usr/local/bin/synth-basic"]
