// 2026-10-20 Codex：由 EdgeOne 节点缓存提供正文，响应头只在验签后按请求设置。
// 发布工具注入现有下载密钥；仓库中不保存生产密钥。
const DOWNLOAD_SECRET = "__EDGEONE_DOWNLOAD_SECRET__";
const encoder = new TextEncoder();
const verificationKey = crypto.subtle.importKey("raw", encoder.encode(DOWNLOAD_SECRET), {name: "HMAC", hash: "SHA-256"}, false, ["verify"]);

function denied(status = 403) {
  return new Response("Download request rejected", {status, headers: {"Cache-Control": "no-store", "Access-Control-Allow-Origin": "*"}});
}

async function handleRequest(request) {
  if (request.method !== "GET" && request.method !== "HEAD") return denied(405);
  const url = new URL(request.url);
  const meta = url.searchParams.get("eo_meta");
  const sig = url.searchParams.get("eo_sig");
  if (url.protocol !== "https:" || !meta || !sig || !url.searchParams.get("token") ||
      url.searchParams.getAll("eo_meta").length !== 1 || url.searchParams.getAll("eo_sig").length !== 1 ||
      url.searchParams.getAll("token").length !== 1 || meta.length > 8192 || !/^[A-Za-z0-9_-]+$/.test(meta) || !/^[a-f0-9]{64}$/.test(sig)) return denied();
  try {
    const signature = Uint8Array.from(sig.match(/../g), value => parseInt(value, 16));
    const data = encoder.encode("edgeone-response-v1\n" + url.pathname + "\n" + meta);
    if (!await crypto.subtle.verify("HMAC", await verificationKey, signature, data)) return denied();
    const raw = atob(meta.replace(/-/g, "+").replace(/_/g, "/").padEnd(Math.ceil(meta.length / 4) * 4, "="));
    const options = JSON.parse(new TextDecoder("utf-8", {fatal: true}).decode(Uint8Array.from(raw, c => c.charCodeAt(0))));
    if (!Number.isSafeInteger(options.exp) || options.exp <= Math.floor(Date.now() / 1000)) return denied();
    for (const field of ["ct", "cd"]) {
      if (options[field] !== undefined && (typeof options[field] !== "string" || options[field].length > 2048 || /[\r\n]/.test(options[field]))) return denied();
    }
    // 清除响应头参数，所有下载文件名共享原对象缓存；不请求 COS 公网域名。
    const token = url.searchParams.get("token");
    url.search = "";
    url.searchParams.set("token", token);
    const headers = new Headers(request.headers);
    headers.set("Host", url.host);
    headers.delete("Authorization");
    headers.delete("Cookie");
    const response = await fetch(url.toString(), {
      method: request.method, headers, redirect: "manual",
      eo: {timeoutSetting: {connectTimeout: 60000, readTimeout: 300000, writeTimeout: 60000}}
    });
    // 不能把源站重定向交给客户端，也不能在异常时绕过本函数。
    if (response.status >= 300 && response.status < 400 && response.status !== 304) return denied(502);
    const output = new Response(response.body, response);
    output.headers.delete("Location");
    if ([200, 206, 304].includes(response.status)) {
      if (options.ct) output.headers.set("Content-Type", options.ct);
      if (options.cd) output.headers.set("Content-Disposition", options.cd);
      output.headers.set("X-Content-Type-Options", "nosniff");
    }
    output.headers.set("X-Download-Via", "edgeone");
    output.headers.set("Access-Control-Allow-Origin", "*");
    output.headers.set("Access-Control-Expose-Headers", "ETag, Content-Length, Content-Range, Accept-Ranges, Content-Disposition, X-Download-Via");
    return output;
  } catch {
    return denied(502);
  }
}

addEventListener("fetch", event => { event.respondWith(handleRequest(event.request)); });
