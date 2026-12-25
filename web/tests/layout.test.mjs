import test from 'node:test';
import assert from 'node:assert/strict';
import {movePanel,contiguous} from '../src/shell/layout.mjs';
test('drag reorder preserves unique panel identities',()=>{
  assert.deepEqual(movePanel(['a','b','c'],'a','c'),['b','c','a']);
  assert.deepEqual(movePanel(['a','b','c'],'c','a'),['c','a','b']);
  assert.deepEqual(movePanel(['a','b'],'x','a'),['a','b']);
});
test('event cursor refuses gaps and foreign sessions',()=>{
  assert.equal(contiguous([{sessionId:'a',seq:5},{sessionId:'a',seq:6}],'a',4),true);
  assert.equal(contiguous([{sessionId:'a',seq:6}],'a',4),false);
  assert.equal(contiguous([{sessionId:'b',seq:5}],'a',4),false);
});
