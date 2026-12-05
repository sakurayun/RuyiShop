import test from "node:test";
import assert from "node:assert/strict";
import {readFileSync} from "node:fs";
import {createHmac, webcrypto} from "node:crypto";
import vm from "node:vm";

const secret = "testSecret123";
const code = readFileSync(new URL("./download-headers.js", import.meta.url), "utf8").replace("__EDGEONE_DOWNLOAD_SECRET__", secret);
function signed(options = {}, path = "/files/%E5%B7%A5%E7%A8%8B.zip") {
  const meta = Buffer.from(JSON.stringify({exp: Math.floor(Date.now()/1000)+600, ct: "application/zip", cd: "attachment; filename*=UTF-8''%E5%B7%A5%E7%A8%8B.zip", ...options})).toString("base64url");
  const sig = createHmac("sha256", secret).update("edgeone-response-v1\n"+path+"\n"+meta).digest("hex");
  return `https://assets.example.com${path}?token=valid&eo_meta=${meta}&eo_sig=${sig}`;
}
function runtime(fetch) {
  const ctx = vm.createContext({crypto:webcrypto, TextEncoder,TextDecoder,URL,Headers,Request,Response,Uint8Array,atob,fetch,addEventListener:()=>{}});
  vm.runInContext(code,ctx);
  return ctx.handleRequest;
}
test("附件响应头在缓存读取后设置，保留Range并共享原对象缓存", async()=>{
  const calls=[];
  const handler=runtime(async(url,init)=>{
    calls.push({url,init});
    return new Response("abc",{status:206,headers:{"Content-Range":"bytes 0-2/10",ETag:'"same"',"Content-Length":"3","EO-Cache-Status":"HIT"}});
  });
  const r=await handler(new Request(signed(),{headers:{Range:"bytes=0-2"}}));
  assert.equal(r.status,206);assert.equal(await r.text(),"abc");assert.match(r.headers.get("Content-Disposition"),/filename\*/);
  assert.equal(r.headers.get("Content-Type"),"application/zip");assert.equal(r.headers.get("Content-Range"),"bytes 0-2/10");
  assert.equal(calls[0].init.headers.get("Range"),"bytes=0-2");assert.equal(calls[0].init.redirect,"manual");
  assert.equal(new URL(calls[0].url).host,"assets.example.com");assert.equal(new URL(calls[0].url).search,"?token=valid");
  await handler(new Request(signed({cd:'attachment; filename="other.zip"'})));
  assert.equal(calls[0].url,calls[1].url);
});
test("HEAD与304保留协议语义",async()=>{
  for(const status of [200,304]){
    const handler=runtime(async(_,init)=>{assert.equal(init.method,"HEAD");return new Response(null,{status,headers:{ETag:'"etag"'}});});
    const r=await handler(new Request(signed(),{method:"HEAD"}));assert.equal(r.status,status);assert.equal(await r.text(),"");assert.equal(r.headers.get("ETag"),'"etag"');
  }
});
test("篡改、过期、重复和缺少签名均不得读取缓存或源站",async()=>{
  const handler=runtime(async()=>{assert.fail("拒绝请求不应fetch");});
  const cases=[signed().replace("eo_sig=","eo_sig=0"),signed({exp:1}),signed()+"&eo_meta=other",signed().replace("/files/","/private/"),signed().replace("token=valid", "token="),signed({cd:"attachment\r\nX-Bad: yes"})];
  for(const url of cases)assert.equal((await handler(new Request(url))).status,403);
});
test("源站重定向或网络失败不回退、不输出COS地址",async()=>{
  for(const fetch of [async()=>new Response(null,{status:302,headers:{Location:"https://bucket.cos.ap-hongkong.myqcloud.com/file"}}),async()=>{throw new Error("network");}]){
    const r=await runtime(fetch)(new Request(signed()));assert.equal(r.status,502);assert.equal(r.headers.get("Location"),null);
  }
});
