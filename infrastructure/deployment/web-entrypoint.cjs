// Always verify the packaged tree before loading Next, including on restart.
const {spawnSync}=require('node:child_process');
if(process.env.ABA_RUNTIME_PROFILE==='production'){
 const origin=new URL(process.env.ABA_PUBLIC_ORIGIN);
 if(origin.protocol!=='https:'||origin.origin!==process.env.ABA_PUBLIC_ORIGIN||
    process.env.API_BASE_URL!=='http://api:8080'||process.env.ABA_LOCAL_LLM_TEST||
    process.env.NODE_ENV!=='production')process.exit(42);
}
const result=spawnSync(process.execPath,['/guard/artifacts.cjs','verify'],{
 env:{...process.env,ABA_WEB_ROOT:'/apps/web',ABA_WEB_SOURCE:'/apps/web'},stdio:'inherit',
});
if(result.error||result.status!==0)process.exit(42);
require('/apps/web/.next/standalone/server.js');
