import test from 'node:test';
import assert from 'node:assert/strict';
import {readFileSync} from 'node:fs';
import {acceptSnapshot,applyPage} from '../src/shell/reconcile.mjs';
const f=JSON.parse(readFileSync(new URL('../../contracts/projection-v1.fixture.json',import.meta.url),'utf8'));
const id=f.snapshot.session.id;
test('shared fixture replays exactly once, stable request ID and authoritative tombstone',()=>{
 const base=acceptSnapshot(null,f.snapshot,id);
 const result=applyPage(base,f.page,id);
 assert.equal(result.watermark,f.expected.watermark);
 assert.equal(result.panels[0].closed,f.expected.closed);
 assert.equal(result.agents[0].requests[0].output,f.expected.output);
 assert.equal(result.agents[0].requests[0].id,f.expected.requestId);
 assert.equal(result.agents[0].requests[0].status,f.expected.status);
 assert.deepEqual(applyPage(result,f.page,id),result);
 assert.equal(acceptSnapshot(result,f.snapshot,id),result);
 assert.equal(base.panels.length,0);
});
test('late/gap/foreign/out-of-order/version corruption triggers resync, never advances',()=>{
 const base=acceptSnapshot(null,f.snapshot,id);
 for(const bad of [
  {...f.page,afterSeq:2},
  {...f.page,events:f.page.events.slice(1)},
  {...f.page,sessionId:'other'},
  {...f.page,events:[f.page.events[1],f.page.events[0],...f.page.events.slice(2)]},
  {...f.page,events:[{...f.page.events[0],payload:{...f.page.events[0].payload,projectionVersion:0}},...f.page.events.slice(1)]}
 ])assert.equal(applyPage(base,bad,id),null);
 assert.equal(base.watermark,1);
});
