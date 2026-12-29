"""Synthetic checks for the disposable schema 51 restore only."""
import json
import re
import secrets
import time
import uuid


def check(ops,base):
    project = base[-1]
    ops.require(re.fullmatch(r"aba-private-restore-[0-9a-f]{12}", project)
                and base[-2] == "-p" and ops.rehearsal.snapshot(base)["schema"] in (51, 52, 53, 54),
                "Telegram probe requires the isolated legal release restore project")
    config = json.loads(ops.invoke(base + ["config", "--format", "json"]))
    for service in ("api", "worker"):
        env = config["services"][service]["environment"]
        ops.require(env["PUBLIC_ORIGIN"] == "https://aba-rehearsal.invalid"
                    and env["TELEGRAM_TRANSPORT"] == "mock"
                    and env["TELEGRAM_EXTERNAL_REQUESTS_AUTHORIZED"] == "false"
                    and env["TELEGRAM_SENDING_ENABLED"] == "false"
                    and env["TELEGRAM_SENDING_KILL_SWITCH"] == "true",
                    "Telegram mock safety controls are required")
    sql = lambda statement: ops.invoke(base + ["exec","-T","postgres","psql","-XqAt","-U","postgres","-d","aba_stage","-v","ON_ERROR_STOP=1"],data=statement)
    ops.require(all(config["services"][role]["environment"].get("SMTP_MODE","") in ("","mailpit") and config["services"][role]["environment"]["SMTP_ADDR"]=="mailpit:1025" for role in ("api","worker")),"requires private Mailpit")
    ops.require(sql("SELECT count(*) FROM platform.active_legal").strip()=="0","registration must initially be closed")
    sql("""INSERT INTO platform.legal_editions(version,effective_at,operator_name,proprietor,inn,ogrnip,address,contact,privacy_contact,consent_required,documents)
VALUES('synthetic-v1',now(),'Synthetic test','Synthetic owner','000000000000','000000000000000','Synthetic address','legal@example.test','privacy@example.test',true,
'{"terms":"Synthetic terms","consent":"Synthetic consent","privacy":"Synthetic privacy","marketing":"Synthetic marketing","offer":"Synthetic offer","dpa":"Synthetic DPA","cookies":"Synthetic cookies"}');
UPDATE platform.legal_activation SET version='synthetic-v1',owner_confirmed=true WHERE singleton;""")

    auth_smoke(ops,base)
    org, user, session = (str(uuid.uuid4()) for _ in range(3))
    token, csrf = (secrets.token_urlsafe(32) for _ in range(2))
    account = 10**11 + secrets.randbelow(10**11)
    # No production token, identity or organization is reused.
    ops.invoke(base + ["exec", "-T", "postgres", "psql", "-XqAt", "-U", "postgres", "-d", "aba_stage",
                       "-v", "ON_ERROR_STOP=1"], data=f"""
BEGIN;
INSERT INTO platform.users(id,email,password_hash,display_name,email_verified_at)
VALUES('{user}','{user}@example.test','invalid-synthetic-hash','Synthetic Telegram smoke',now());
INSERT INTO platform.organizations(id,name,is_test) VALUES('{org}','Synthetic Telegram smoke',true);
INSERT INTO platform.organization_members(organization_id,user_id,role) VALUES('{org}','{user}','owner');
INSERT INTO platform.sessions(id,user_id,token_hash,csrf_hash,expires_at,idle_expires_at)
VALUES('{session}','{user}',sha256('{token}'::bytea),sha256('{csrf}'::bytea),
       now()+interval '5 minutes',now()+interval '5 minutes');
COMMIT;
""")
    js = """
const fs = require('node:fs');
const {org,token,csrf,account} = JSON.parse(fs.readFileSync(0,'utf8'));
const base = 'http://api:8080/api/v1/organizations/' + org + '/integrations/telegram';
const headers = {'Content-Type':'application/json','Origin':'https://aba-rehearsal.invalid',
             'Cookie':'__Host-aba_session=' + token,'X-CSRF-Token':csrf};
async function post(endpoint, data) {
  const r = await fetch(base + endpoint,{method:'POST',headers,body:JSON.stringify(data),
                                    signal:AbortSignal.timeout(10000)});
  if (!r.ok) throw Error('mock Telegram API ' + endpoint + ': ' + r.status);
}
(async () => {
  const accepted=await fetch('http://api:8080/api/v1/auth/privacy',{method:'POST',headers,body:JSON.stringify({kind:'dpa',scope:org,version:'synthetic-v1',accepted:true})});
  if(accepted.status!==204)throw Error('DPA acceptance failed');
  await post('/connect',{token:'mock:' + account});
  await post('/synthetic-updates',{update_id:1,message:{message_id:1,from:{id:account},
      chat:{id:account,type:'private'},text:'Synthetic Telegram rehearsal'}});
})().catch(err => {console.error(err.message); process.exitCode = 1;});
"""
    ops.invoke(base + ["exec", "-T", "web", "/usr/bin/node", "-e", js],
               data=json.dumps(dict(org=org, token=token, csrf=csrf, account=account)))
    for _ in range(30):
        result = ops.rehearsal.sql(base, f"""
SELECT count(*) FROM platform.telegram_inbox i
JOIN platform.telegram_principals p ON p.integration_id=i.integration_id AND p.conversation_id=i.conversation_id
JOIN platform.conversations c ON c.organization_id=i.organization_id AND c.id=i.conversation_id
WHERE i.organization_id='{org}' AND i.update_id=1 AND i.status='done' AND i.attempts=1
  AND i.chat_id={account} AND p.user_id={account} AND c.is_test
  AND EXISTS (SELECT 1 FROM platform.messages m WHERE m.organization_id=c.organization_id
          AND m.conversation_id=c.id AND m.role='customer' AND m.content='Synthetic Telegram rehearsal');
""")
        if result == "1":
            print("PASS Telegram mock API, worker completion and test principal", flush=True)
            return
        time.sleep(1)
    raise ValueError("Telegram mock worker did not complete the synthetic inbox item")

def auth_smoke(ops,base):
    js = r"""
const {randomUUID} = require('node:crypto');
const email = randomUUID()+'@example.test';
const root = 'http://api:8080/api/v1/';
const headers = {'content-type':'application/json', origin:'https://aba-rehearsal.invalid'};
async function post(path,body) {
  const r = await fetch(root+path,{method:'POST',headers,body:JSON.stringify(body)});
  if (!r.ok) throw Error(path+' HTTP '+r.status);
  return r;
}
(async ()=>{
  const {challenge} = await (await post('auth/email-code',{email,consent_version:'synthetic-v1'})).json();
  for(let i=0;i<30;i++) {
    const list = await (await fetch('http://mailpit:8025/api/v1/messages')).json();
    const message = list.messages.find(m=>m.To.some(t=>t.Address===email));
    if(message) {
      const detail = await (await fetch('http://mailpit:8025/api/v1/message/'+message.ID)).json();
      const code = detail.Text.match(/\b[0-9]{6}\b/)?.[0];
      if(!code) throw Error('mail code missing');
      const verified = await post('auth/email-code/verify',{email,challenge,code,legal_version:'synthetic-v1'});
      const cookie = verified.headers.getSetCookie().find(c=>c.startsWith('__Host-aba_session='));
      if(!cookie || !cookie.includes('HttpOnly') || !cookie.includes('Secure')) throw Error('secure cookie missing');
      const organizations = await fetch(root+'organizations',{headers:{cookie:cookie.split(';')[0]}});
      if(!organizations.ok || (await organizations.json()).items.length) throw Error('account workspace invalid');
      const receipts=await fetch(root+'auth/privacy',{headers:{cookie:cookie.split(';')[0]}});
      if(!receipts.ok || (await receipts.json()).events.length!==2)throw Error('registration receipts missing');
      return;
    }
    await new Promise(resolve=>setTimeout(resolve,500));
  }
  throw Error('Mailpit delivery timed out');
})().catch(err=>{console.error(err.message);process.exitCode=1;});
"""
    batch = ops.invoke(base + ["exec", "-T", "web", "/usr/bin/node", "-e", js])
    if batch.strip():
        raise ValueError("unexpected auth smoke output")
