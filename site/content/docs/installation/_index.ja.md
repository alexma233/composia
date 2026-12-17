---
title: "インストール"
date: '2026-05-26T00:00:00+08:00'
weight: 10
---

Composia には 3 つのランタイムバイナリとイメージがあります:

| コンポーネント | 目的 |
|-----------|---------|
| `composia-controller` | API、Web UI、タスクキュー、期待状態 Git リポジトリ、コントローラー側の統合を実行します。 |
| `composia-agent` | 各 Docker ノード上で実行され、Docker Compose 操作を実行します。 |
| `composia` | ターミナル、スクリプト、自動化のための CLI。 |

## 既存環境のアップグレード

コントローラー、すべてのエージェント、CLI はまとめてアップグレードしてください。できるだけ、待機中や実行中のタスクがないときに行ってください。

## 方法の選択

| 方法 | 最適な用途 |
|--------|----------|
| [Docker Compose](docker-compose/) | コントローラー、ローカルエージェント、Web UI を含む高速なオールインワンデプロイ。 |
| [パッケージマネージャーとバイナリ](package-managers/) | 非コンテナインストール、OS パッケージ、Nix、AUR、手動アーカイブ。 |
| [設定](configuration/) | 設定ファイル、Web アクセス、age 鍵のセットアップ、完全なグローバル設定リファレンス。 |

[独立した Web UI からの移行](/docs/installation/migrate-web/)

ソースビルドについては [開発者ガイド: ソースビルド](/docs/developer-guide/source-build/) を参照してください。
