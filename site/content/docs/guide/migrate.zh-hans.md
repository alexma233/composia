---
title: "迁移"
date: '2026-05-26T00:00:00+08:00'
weight: 45
---

将服务从一个节点迁移到另一个节点，同时保持数据完整性。迁移任务协调源节点和目标节点之间的备份、停止、恢复、启动和 DNS 更新步骤。

## 配置

迁移期间携带的数据项必须在 `data_protect` 中同时具有 `backup` 和 `restore` 操作。在 `migrate` 中声明它们：

```yaml
name: my-app
nodes:
  - main

data_protect:
  data:
    - name: uploads
      backup:
        strategy: files.copy
        include:
          - my-app-uploads
      restore:
        strategy: files.copy
        include:
          - my-app-uploads

migrate:
  data:
    - name: uploads
```

| 键 | 类型 | 必填 | 描述 |
|-----|------|----------|-------------|
| `name` | `string` | 是 | 必须引用同时具有备份和恢复操作的 `data_protect.data[].name`。 |
| `enabled` | `bool` | 否 | 启用或禁用此项的迁移。 |

## 执行迁移

**Web UI：**
1. 打开服务详情页面。
2. 使用迁移控件选择源节点和目标节点。
3. 点击**迁移**。

**CLI：**

```bash
composia service my-app migrate --source main --target edge-1 --wait --follow --timeout 30m
```

## 迁移步骤

1. **导出数据** — 在源节点上为每个已配置的数据项运行备份任务。
2. **停止源实例** — 运行 `docker compose down`，移除 Caddy 配置。
3. **在源节点重载 Caddy** — 从源 Caddy 实例中移除代理条目。
4. **在目标节点恢复数据** — 在目标节点上为每个数据项运行恢复任务。
5. **在目标节点部署** — 运行 `docker compose up -d`，同步 Caddy 配置。
6. **在目标节点重载 Caddy** — 在目标 Caddy 实例上应用代理条目。
7. **更新 DNS** — 更新 DNS 记录以指向目标节点。
8. **写入配置** — 更新 `composia-meta.yaml` 中的 `nodes`，提交到 Git。

## 注意事项

- 服务必须已部署在源节点上，且目标节点必须在线。
- 迁移会导致短暂停机。请在低峰时段执行。
- 源实例在数据传输前会停止以保证一致性。
- 迁移时不要使用 `database.pgdumpall` / `database.pgimport`。它们要求数据库容器运行，但迁移会先停止源服务，并在恢复后才部署目标服务。

## 回滚

状态回滚目前仅在 Web UI 中提供。打开迁移任务详情，选择与失败步骤对应的恢复操作，然后启动回滚。

| 操作 | 说明 |
|--------|-------------|
| `deploy_source` | 在原始源节点上重新部署服务。 |
| `stop_target` | 停止并清理目标节点上的服务。 |
| `rollback_dns` | 将 DNS 记录同步回源节点。 |

CLI 目前还没有 `task rollback` 命令，但仍可通过以下命令检查并跟踪迁移任务：

```bash
composia task wait --follow --timeout 30m <task-id>
```

## 另请参阅

- [备份](/docs/guide/backups/) — Rustic 设置与备份配置。
- [服务配置](/docs/guide/service/) — `data_protect` 和 `migrate` 字段参考。
