## Misskeyイベント管理ツールAPI

MisskeyのMiAuth認証を利用したスケジュール調整ツールのAPIです。
イベントの作成や参加者の管理、期日通知をMisskeyアカウントで行えます。

## 必須環境

- Go 1.26以上
- PostgreSQL 16
- Docker（推奨）

### 本番環境

`.env.example`を`.env`にコピーして値を設定し、Docker Composeで起動します。

cp .env.example .env
docker compose up -d

### 開発環境

開発用の`.env.dev`には既に値が設定されています。Docker Composeを使わず手動で起動する場合は以下です。

cp .env.dev .env
go run ./cmd/server

Docker Composeを使う場合は以下で起動します。

docker compose -f docker-compose.dev.yml up -d

### 設定

環境変数の詳細は`.env.example`を参照してください。

### シークレットと本番運用

- `JWT_SECRET` / `JWT_REFRESH_SECRET` は 32 バイト以上のランダム値を使用してください（例: `openssl rand -base64 48`）。これらをローテーションすると既存の全セッションが無効になり、ユーザーは再ログインが必要になります。
- `ENCRYPTION_KEY` は正確に 32 バイトである必要があります。変更すると保存済みの Misskey トークンを復号できなくなり、全ユーザーが再ログイン（再暗号化）する必要があります。
- Cloudflare Tunnel などのリバースプロキシ配下で稼働する場合は `TRUST_PROXY=true` を設定してください。この場合、オリジンサーバーを直接公開しないでください。
- `BLOCK_PRIVATE_INSTANCES` はデフォルト `false` です。許可リストのインスタンスがすべて公開インスタンスである場合のみ `true` にしてください。有効化すると LAN や `host.docker.internal` への接続もブロックされます。
- `DEV_MODE` は開発専用です。`true` にすると HTTP での MiAuth と localhost オリジンの CORS が許可されるため、本番環境では必ず `false` にしてください。

## フロントエンド配信（OGP付き）

Goサーバーはビルド済みのフロントエンド(`frontend/dist`)を`static/frontend_dist`へ
コピーして起動すると、SPA本体と `https://<host>/events/{id}` のOGP（イベント名を
`og:title` にしたHTML）を同オリジンで配信します。

ビルド前に以下を実行してください（フロントエンドリポジトリ側）。

```sh
# frontend リポジトリ
npm run build
cp -r dist/. ../backend/static/frontend_dist/
```

Dockerビルドも含め、`static/frontend_dist` に `index.html` があればそのまま組み込まれます
（無い場合はプレースホルダのみが組み込まれます）。

### Netlify + バックエンドの分割構成で稼働する場合

フロントをNetlifyに置いたままOGPも出したい場合は、NetlifyのEdge FunctionがイベントIDをバックエンドへプロキシします。  
このルートはOGP注入済みのSPA HTMLを返します。

- Netlifyサイトに環境変数 `BACKEND_PUBLIC_URL`（例 `https://api.example.com`）を設定
- バックエンドは `og:url` 組み立て時に Edge Function が付与する `X-Forwarded-Host`/`X-Forwarded-Proto` を尊重します
