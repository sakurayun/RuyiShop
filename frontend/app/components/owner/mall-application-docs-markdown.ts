import { APP_ARCH_EXTRA, APP_PLATFORM_CELLS } from "~/lib/app-platforms"

export type ApplicationDocsMarkdownInput = {
  productName: string
  productCode: string
  origin: string
  endpoint: string
  localHost: boolean
}

export const capabilitiesSnippet = `{
  "identifier": "desktop-updater",
  "windows": ["main"],
  "permissions": [
    "core:default",
    "updater:default",
    "process:allow-restart"
  ]
}`

export function tauriConfSnippet(endpoint: string) {
  return `{
  "bundle": {
    "createUpdaterArtifacts": true
  },
  "plugins": {
    "updater": {
      "pubkey": "YOUR_MINISIGN_PUBLIC_KEY",
      "endpoints": [
        ${JSON.stringify(endpoint)}
      ]
    }
  }
}`
}

export function checkJsSnippet() {
  return `import { check } from "@tauri-apps/plugin-updater";
import { relaunch } from "@tauri-apps/plugin-process";

const license = await loadPurchasedLicense(); // psapp_...

const update = await check({
  headers: {
    Authorization: "Bearer " + license,
  },
});

if (update) {
  await update.downloadAndInstall();
  await relaunch();
}`
}

export function checkRustSnippet() {
  return `use tauri_plugin_updater::UpdaterExt;

let license = load_purchased_license(); // psapp_...
let update = app
    .updater_builder()
    .header("Authorization", format!("Bearer {license}"))?
    .build()?
    .check()
    .await?;

if let Some(update) = update {
    update.download_and_install(|_, _| {}, || {}).await?;
    app.restart();
}`
}

export function licenseFetchSnippet() {
  return `// 需买家登录后的网页 JWT。订单号来自购买成功页。
const res = await fetch("/api/v1/mall/orders/" + orderCode + "/apps", {
  headers: { Authorization: "Bearer " + accessToken },
});
const body = await res.json();
const license = body.data.licenses[0].token; // psapp_...
// 把 license 安全存到本机，之后 check() 每次带上`
}

export function oauthAuthorizeSnippetText(origin: string) {
  const url = `${origin}/oauth/authorize`
  return `const params = new URLSearchParams({
  client_id: "psc_YOUR_CLIENT",
  redirect_uri: "http://127.0.0.1:17890/callback",
  scope: "profile mall:app-license",
  state: crypto.randomUUID(),
  code_challenge: CODE_CHALLENGE, // S256(code_verifier)
  code_challenge_method: "S256",
});
open(${JSON.stringify(url)} + "?" + params.toString());`
}

export function oauthTokenSnippetText(tokenURL: string) {
  return `const res = await fetch(${JSON.stringify(tokenURL)}, {
  method: "POST",
  headers: { "Content-Type": "application/x-www-form-urlencoded" },
  body: new URLSearchParams({
    grant_type: "authorization_code",
    client_id: "psc_YOUR_CLIENT",
    code: AUTH_CODE,
    redirect_uri: "http://127.0.0.1:17890/callback",
    code_verifier: CODE_VERIFIER,
  }),
});
const tok = await res.json();
// tok.access_token 以 pso_at_ 开头
// tok.expires_in 只是这枚 token 的寿命，不是商品授权期限`
}

export function oauthLicenseFetchSnippet(licenseURL: string) {
  return `const res = await fetch(${JSON.stringify(licenseURL)}, {
  headers: { Authorization: "Bearer " + oauthAccessToken }, // pso_at_...
});
const body = await res.json();
if (!body.data.purchased) {
  // 引导去商城购买
}
if (body.data.status === "expired") {
  // 引导续费
}
// 同一 token 也可作为 check() 的 Bearer`
}

export function oauthLicenseJSONExample(productCode: string) {
  return `{
  "code": 0,
  "msg": "ok",
  "data": {
    "product_id": 1,
    "product_code": ${JSON.stringify(productCode)},
    "product_name": "示例应用",
    "purchased": true,
    "active": true,
    "permanent": false,
    "status": "active",
    "starts_at": "2026-08-01T12:00:00Z",
    "expires_at": "2027-08-01T12:00:00Z",
    "validity_seconds": 31536000,
    "order_code": "O20260801001",
    "update_endpoint": "/api/v1/mall/apps/${productCode}/updates/{{target}}/{{arch}}/{{current_version}}"
  }
}`
}

function fence(lang: string, body: string) {
  return "```" + lang + "\n" + body.replace(/\n$/, "") + "\n```"
}

function platformTable() {
  const rows = [...APP_PLATFORM_CELLS, ...APP_ARCH_EXTRA]
    .map((row) => `| ${row.os} ${row.archLabel} | \`${row.target}\` | \`${row.arch}\` |`)
    .join("\n")
  return `| 系统 | target | arch |\n| --- | --- | --- |\n${rows}`
}

/** 整篇接入文档的 Markdown，可直接粘贴给 Agent 当提示词。 */
export function buildApplicationDocsMarkdown(input: ApplicationDocsMarkdownInput) {
  const name = input.productName.trim() || "应用"
  const code = input.productCode.trim() || "YOUR_PRODUCT_CODE"
  const origin = input.origin.replace(/\/$/, "")
  const licenseApiPath = `/api/v1/oauth/apps/${code}/license`
  const licenseApiURL = origin ? `${origin}${licenseApiPath}` : licenseApiPath
  const authorizeURL = origin ? `${origin}/oauth/authorize` : "/oauth/authorize"
  const tokenURL = origin ? `${origin}/api/v1/oauth/token` : "/api/v1/oauth/token"
  const confJson = tauriConfSnippet(input.endpoint)
  const localNote = input.localHost
    ? "\n> 当前后台开在本机。发给用户的端点请改成他们能访问的公网域名，不要用 localhost。\n"
    : ""

  return `# 把「${name}」接到本店 · Agent 提示词

请根据这份文档，把桌面应用接到该商店。目标只有两件事：

1. **Tauri 2 已购动态更新**（不是独立 UpdateServer，没有匿名 \`latest.json\`）
2. **OAuth2 查询本商品的购买授权期限**

## 约束

- 不要发明未列出的接口、字段或状态码。
- 本商品 \`code\` 固定为 \`${code}\`。
- 首装和自动更新都要已购校验。
- OAuth access token 的 \`expires_in\`、授权记录截止时间，都**不是**商品授权期限。商品期限来自订单 SKU「有效期」快照。
- 授权期限接口**不返回** \`psapp_\` 明文。
- 安装包走订单页下载；HMAC 签名 URL 只给 updater。
${localNote}
## 本商品

| 项 | 值 |
| --- | --- |
| 名称 | ${name} |
| code | \`${code}\` |
| 更新端点 | \`${input.endpoint}\` |
| 授权期限接口 | \`${licenseApiURL}\` |
| 授权页 | \`${authorizeURL}\` |
| 换 token | \`${tokenURL}\` |
| 必需 OAuth scope | \`mall:app-license\` |

## 1. 原理

1. 商品挂在「应用程序」分类，附件页发布 semver 版本，上传各平台更新包和 .sig。
2. 上架后，买家购买并支付，订单页出现 \`psapp_\` 许可证。
3. 桌面端把许可证存起来，每次检查更新带到 Header。无更新返回 204；有更新返回 200，JSON 里的 \`url\` 是 1 小时 HMAC 签名链接，Tauri 会自己下载，不必再带 Header。
4. 接入本店登录时，用 OAuth2 申请 \`mall:app-license\`，即可查询本商品的购买授权期限。

## 2. 更新端点

直接贴进 \`plugins.updater.endpoints\`。Tauri 会替换 \`{{target}}\`、\`{{arch}}\`、\`{{current_version}}\`。

${fence("text", input.endpoint)}

## 3. tauri.conf.json

\`pubkey\` 填 \`tauri signer generate\` 得到的公钥（和上传 .sig 时用的私钥配对）。依赖 \`tauri-plugin-updater\` 与 \`@tauri-apps/plugin-updater\`。

${fence("json", confJson)}

capabilities（示例）：

${fence("json", capabilitiesSnippet)}

## 4. 检查更新

必须在 \`check()\` / \`updater_builder()\` 上传入许可证。不要把 token 拼进 URL。

### JavaScript / TypeScript

${fence("ts", checkJsSnippet())}

### Rust

${fence("rust", checkRustSnippet())}

Bearer 可以是：

- \`psapp_\` 许可证
- 网页会话 JWT（同一用户已购）
- 带 \`mall:app-license\` 的 OAuth access token（\`pso_at_\`）

桌面端请用前两种或 OAuth，不要把用户 JWT 写进客户端。

## 5. 许可证从哪里来

明文 token 只出现在买家订单接口。桌面端可以让用户从订单页复制，或登录后拉取并本地保存。

\`GET /api/v1/mall/orders/:code/apps\`

${fence("ts", licenseFetchSnippet())}

## 6. 用 OAuth2 读取授权期限

接入本店登录的应用，用用户授权给你的 access token 查询**这一款商品**的购买许可还剩多久。

### 店主先做

1. 在本商品「附件」的「登录与授权」创建客户端（默认勾选 \`profile\` 与 \`mall:app-license\`）。不要在「OAuth 应用」页空白新建。桌面端请用**公共客户端 + PKCE**，不要把密钥写进安装包。
2. 回调填 loopback，例如 \`http://127.0.0.1:17890/callback\`。本店允许改端口，path 必须和登记的一致。
3. 按需设置每用户设备上限（默认 2；填 0 不限制）以及「默认发放给所有已注册用户」。
4. 若许可要有限期：在商品「规格 / SKU」加一条「许可证有效期」轴。不设轴则按永久有效。改规格后需重新生成 SKU。已下过的订单仍用下单时的快照。
5. 用户若以前授过权，需要再授权一次才会带上新的 scope。

### 1) 打开授权页

在系统浏览器打开商店授权页（不是 API）。\`scope\` 至少包含 \`profile mall:app-license\`。公共客户端必须带 PKCE（S256）。

${fence("ts", oauthAuthorizeSnippetText(origin))}

### 2) 用授权码换 token

回调拿到 \`code\` 后，POST 到令牌端点。返回里的 \`expires_in\` 只表示这枚 access token 多久作废。

${fence("ts", oauthTokenSnippetText(tokenURL))}

### 3) 查询本商品授权期限

\`GET ${licenseApiPath}\`

Bearer 必须是上一步的 \`pso_at_\` access token，且已授予 \`mall:app-license\`。只返回当前授权用户自己的记录。同一枚 token 也可作为检查更新的 Bearer。

${fence("ts", oauthLicenseFetchSnippet(licenseApiURL))}

成功响应示例：

${fence("json", oauthLicenseJSONExample(code))}

| 字段 | 含义 |
| --- | --- |
| purchased | 是否已购（含默认发放许可证；未关闭的已付订单） |
| active | 现在是否仍有效 |
| permanent | 是否永久有效 |
| status | \`none\` 未购 / \`active\` 有效 / \`expired\` 已过期 |
| starts_at | 起算时刻，优先付款时间 |
| expires_at | 到期时刻；永久则省略 |
| order_code | 采用的那笔订单 |
| update_endpoint | 可直接贴进 Tauri 更新检查的端点模板 |

## 7. 协议与状态码

更新检查 \`GET /api/v1/mall/apps/${code}/updates/:target/:arch/:current_version\`：

| 状态 | 含义 |
| --- | --- |
| 200 | 有更高 published 版本。响应是裸 JSON，不要包 \`{ code, data }\`：\`version / notes / pub_date / url / signature\` |
| 204 | 已是最新，或该 target/arch 没有 published 更新包。 |
| 401 / 403 | 缺许可证、许可证吊销、未购买、授权已过期、商品未上架。 |

安装包请走订单页下载，不要用制品 HMAC 链接（只签 updater）。

## 8. 平台对照

路径里的 target / arch 必须与附件矩阵一致，大小写敏感。

${platformTable()}

## 9. 签名 .sig

1. 生成密钥：\`npm run tauri signer generate -w ~/.tauri/myapp.key\`
2. 构建更新包（如 NSIS zip、macOS tar.gz、AppImage tar.gz）。
3. 签名后得到 \`.sig\` 文件。在附件页该平台的「更新包」槽上传制品，并把 .sig **全文**贴进去（或选 .sig 文件）。
4. 公钥写进 \`tauri.conf.json\` 的 \`plugins.updater.pubkey\`。

## 10. 常见问题

**为什么一定要登录购买？**  
检查更新按已购校验。没有有效许可证时检查接口返回 401/403，不会下发更新包地址。OAuth 登录本身不要求已购。

**用户没买也能授权登录吗？**  
可以。授权页不拦截未购。桌面端请用 \`GET /api/v1/oauth/apps/${code}/license\`，若 \`data.purchased\` 为 false，在应用内提示去商城购买。

**同时登录设备数有上限吗？**  
由本商品「登录与授权」的设备上限决定，默认 2；填 0 不限制。用户在授权页勾选并吊销其他设备后才能继续授权。刷新令牌不占新名额。

**怎么知道用户买了多久？**  
用 OAuth access token 调 \`GET /api/v1/oauth/apps/${code}/license\`。看 \`data.permanent\` / \`data.expires_at\` / \`data.status\`。不要用 token 接口返回的 \`expires_in\`。

**草稿版本会推给用户吗？**  
不会。只有 published，且版本号高于当前，该平台有 updater 时才返回 200。

**同一平台能传多个安装包吗？**  
可以，例如 .exe 和 .zip。更新包每个平台只能一份，因为 Tauri 只要一个 url。

**关掉订单后还能更新吗？**  
不能。关闭视为作废，许可证会吊销。
`
}