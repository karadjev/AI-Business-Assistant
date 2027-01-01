import {createServer} from 'node:http';
const products=[['customer','CUSTOMER_SUPPORT'],['sales','SALES'],['product_inventory','INVENTORY'],['marketing','MARKETING'],['finance','FINANCE'],['analytics','ANALYTICS'],['business_manager','BUSINESS_MANAGER']].map(([agent_id,code])=>({agent_id,code,monthly_price_kopecks:299000}));
const marketplace={currency:'RUB',products,full_business:{code:'FULL_BUSINESS',monthly_price_kopecks:1800000}};
const legalKinds=['terms','offer'];
createServer((req,res)=>{
 res.setHeader('content-type','application/json');
 res.setHeader('cache-control','no-store');
 if(req.method!=='GET'){res.statusCode=405;res.end('{}');return;}
 if(req.url==='/api/v1/subscription-plans') {res.end(JSON.stringify(marketplace));return;}
 if(req.url?.startsWith('/api/v1/legal/')) {
  const kind=req.url.split('/').at(-1);
  if(legalKinds.includes(kind)) {res.end(JSON.stringify({version:'synthetic-review-v1',effective:'2027-01-01T00:00:00Z',seller_status:'self_employed',operator:'Синтетический тест',proprietor:'Тестовый Продавец',inn:'990000000041',ogrnip:null,address:'TEST ADDRESS',contact:'seller@example.test',privacy_contact:'privacy@example.test',text:'Синтетический тестовый документ для проверки маршрута модерации.'}));return;}
  res.statusCode=404;res.end('{}');return;
 }
 res.statusCode=404;res.end('{}');
}).listen(18080,'127.0.0.1',()=>console.log('Synthetic, read-only price fixture on loopback'));
