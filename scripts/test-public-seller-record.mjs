import {test} from 'node:test';
import assert from 'node:assert/strict';
import {parsePublicSeller} from '../apps/web/src/lib/public-seller-record.ts';

// Synthetic checksum-valid fixture, not a verified tax identifier or real person's details.
const digits = [...'9900000000'].map(Number);
for (const weights of [[7,2,4,10,3,5,9,4,6,8],[3,7,2,4,10,3,5,9,4,6,8]]) {
  digits.push(weights.reduce((s,w,i) => s+w*digits[i],0)%11%10);
}
const valid = {ownerApproved:true,fullName:'Тестовый Продавец',inn:digits.join(''),status:'self_employed',email:'seller@example.test'};
const parse = value => parsePublicSeller(JSON.stringify(value));

test('approved record has defined public fields only', () => {
  const record = parse({...valid,phone:'+10000000000',password:'NEVER_DISPLAY'});
  assert.deepEqual(record,{fullName:valid.fullName,inn:valid.inn,status:'Самозанятый',email:valid.email,phone:'+10000000000'});
  assert.equal(parse(valid).phone,undefined);
});

test('unapproved, malformed and checksum-invalid records fail closed', () => {
  assert.equal(parsePublicSeller(undefined),null);
  assert.equal(parsePublicSeller('{'),null);
  assert.equal(parse({...valid,ownerApproved:false}),null);
  assert.equal(parse({...valid,ownerApproved:'true'}),null);
  assert.equal(parse({...valid,inn:valid.inn.slice(0,-1)+((digits.at(-1)+1)%10)}),null);
  for (const phone of ['','phone','javascript:alert(1)','+00000000000','+1 0000000000',12345]) {
    assert.equal(parse({...valid,phone}),null);
  }
  assert.equal(parse({...valid,publicAddress:'ул. Тестовая, 1'}).publicAddress,'ул. Тестовая, 1');
  for (const publicAddress of ['x','x\ny','a'.repeat(401),123]) {
    assert.equal(parse({...valid,publicAddress}),null);
  }
});
