import test from 'node:test';
import assert from 'node:assert/strict';
import {mergeConversationTimeline,reconcileTimelineRows,TimelinePositionIndex} from '../entry/src/main/ets/core/ConversationTimeline.ts';
const message=(id,role,at)=>({id,role,at});
test('plans follow the complete answer even when created during its streamed text',()=>{
 const entries=mergeConversationTimeline([message('ask','user',10),message('work','work',12),message('answer','assistant',20),message('next','user',30)],[{id:'plan',at:15}]);
 assert.deepEqual(entries.map(row=>row.id),['message:ask','message:work','message:answer','feed:plan','message:next']);
});
test('late receipts stay after the last exchange and input ties stay together',()=>{
 const entries=mergeConversationTimeline([message('text','user',10),message('image','user',10),message('answer','assistant',20)],[{id:'same-time',at:10},{id:'receipt',at:40}]);
 assert.deepEqual(entries.map(row=>row.id),['message:text','message:image','message:answer','feed:same-time','feed:receipt']);
});
test('overlapping feed pages upsert identities in stable time order',()=>{
 const entries=mergeConversationTimeline([message('next','user',30)],[{id:'b',at:20},{id:'a',at:20},{id:'b',at:20}]);
 assert.deepEqual(entries.map(row=>row.cardId).filter(Boolean),['a','b']);
});
test('a cached message with no clock does not split an exchange around a card',()=>{
 const entries=mergeConversationTimeline([message('cached','user',0),message('answer','assistant',0)],[{id:'receipt',at:10}]);
 assert.deepEqual(entries.map(row=>row.id),['message:cached','message:answer','feed:receipt']);
});

test('history reconciliation describes a prepend and append without replacing its observed array',()=>{
 const current=[{id:'b',text:'old'},{id:'c',text:'C'}],identity=current,mutations=[];
 const observed=new Proxy(current,{get(target,key,receiver){if(key==='splice')return(...args)=>{mutations.push(args.slice(0,2));return Array.prototype.splice.apply(target,args);};return Reflect.get(target,key,receiver);}});
 const next=[{id:'a',text:'A'},{id:'b',text:'updated'},{id:'c',text:'C'}];reconcileTimelineRows(observed,next);assert.equal(current,identity);assert.deepEqual(current,next);assert.deepEqual(mutations,[[0,0]]);
 mutations.length=0;reconcileTimelineRows(observed,[...next,{id:'d',text:'D'}]);assert.deepEqual(mutations,[[3,0]]);assert.equal(current[1].text,'updated');
});
test('history reconciliation handles reorder, withdrawal and same-ID request revisions',()=>{
 const current=[{id:'a',raw:'v1'},{id:'b',raw:'v1'},{id:'c',raw:'v1'}];
 for(const next of [[{id:'b',raw:'v2'},{id:'a',raw:'v1'}],[{id:'b',raw:'v3'},{id:'a',raw:'v1'}],[]]){reconcileTimelineRows(current,next);assert.deepEqual(current,next);}
});

test('one refresh can insert history and live replies while retaining the visible middle run',()=>{
 const current=[{id:'b'},{id:'c'},{id:'d'}],mutations=[];
 const observed=new Proxy(current,{get(target,key,receiver){if(key==='splice')return(...args)=>{mutations.push(args.slice(0,2));return Array.prototype.splice.apply(target,args);};return Reflect.get(target,key,receiver);}});
 const next=[{id:'a'},{id:'b'},{id:'c'},{id:'d'},{id:'e'}];reconcileTimelineRows(observed,next);assert.deepEqual(current,next);assert.deepEqual(mutations,[[0,0],[4,0]]);
});

test('new stream frames only rebind rows whose contents changed', () => {
  const first={id:'prompt',body:{}}, tail={id:'reply',body:{}}, current=[first, tail];
  const writes=[];
  const observed=new Proxy(current,{set(target,key,value){writes.push(key);return Reflect.set(target,key,value);}});
  const nextTail={...tail,body:{text:'new delta'}};
  reconcileTimelineRows(observed,[{...first},nextTail],(a,b)=>a.body===b.body);
  assert.deepEqual(writes,['1']);assert.equal(current[0],first);assert.equal(current[1],nextTail);
});

test('pruning a contiguous history window emits one native removal and retains surviving row objects',()=>{
  const source=Array.from({length:6000},(_,i)=>({id:'m'+i}));
  const rows=source.slice(), mutations=[];
  const observed=new Proxy(rows,{get(target,key,receiver){if(key==='splice') return (...args)=>{
    mutations.push(args.slice(0,2));return Array.prototype.splice.apply(target,args);
  }; return Reflect.get(target,key,receiver);}});
  const keep=source.slice(2650);
  reconcileTimelineRows(observed, keep);
  assert.deepEqual(mutations,[[0,2650]]);
  assert.equal(rows[0],keep[0]);assert.equal(rows.at(-1),keep.at(-1));
});

test('large initial restoration and mixed prepend, delete and reorder match the requested timeline',()=>{
  const source=Array.from({length:135000},(_,i)=>({id:'m'+i}));
  const current=[];
  reconcileTimelineRows(current,source);
  assert.equal(current.length,source.length);assert.equal(current[131012],source[131012]);
  const next=[{id:'history'},source[0],source[3],{id:source[2].id,updated:true},source.at(-1)];
  reconcileTimelineRows(current,next);
  assert.deepEqual(current,next);
});


test('timeline navigation resolves both message IDs in first-visible-row order', () => {
  const first = { id: 'first', readingId: 'read-one', message: { itemId: 'item-one', id: 'display' } };
  const last = { id: 'last', readingId: 'read-two', message: { itemId: 'display', id: 'item-one' } };
  const rows = [first, last];
  const index = new TimelinePositionIndex();
  assert.equal(index.get(rows, 0, 'message', 'display'), 0);
  assert.equal(index.get(rows, 0, 'message', 'item-one'), 0);
  assert.equal(index.get(rows, 0, 'line', 'display'), -1);
  assert.equal(index.get(rows, 0, 'reading', 'read-two'), 1);
  assert.equal(reconcileTimelineRows(rows, [last, first]), true);
  assert.equal(index.get(rows, 1, 'line', 'last'), 0);
  assert.equal(index.get(rows, 1, 'reading', 'read-one'), 1);

  const replacement = { ...last, message: { id: 'new-display', itemId: 'new-item' } };
  assert.equal(reconcileTimelineRows(rows, [replacement, first]), true);
  assert.equal(index.get(rows, 2, 'message', 'new-display'), 0);
  assert.equal(index.get(rows, 2, 'message', 'new-item'), 0);
  assert.equal(index.get(rows, 2, 'message', 'display'), 1);
});

test('repeated unchanged reconciliations reuse the index for a 2,000-row timeline', () => {
  const index = new TimelinePositionIndex();
  let builds = 0, revision = 0;
  const rows = Array.from({ length: 2000 }, (_, i) => ({
    id: 'row-' + i, message: { id: 'display-' + i, itemId: 'item-' + i },
    get readingId() { builds++; return 'read-' + i; }
  }));
  const equivalent = rows.map(row => ({ id: row.id, message: row.message }));
  for (let round = 0; round < 5; round++) {
    const changed = reconcileTimelineRows(rows, equivalent, (old, next) => old.message === next.message);
    assert.equal(changed, false);
    if (changed) revision++;
    for (let i = 0; i < rows.length; i++) assert.equal(index.get(rows, revision, 'message', 'display-' + i), i);
  }
  assert.equal(builds, rows.length);
  assert.equal(reconcileTimelineRows(rows, []), true);
  assert.equal(index.get(rows, ++revision, 'message', 'display-0'), -1);
});

test('reversing retained rows reads a linear number of IDs and keeps the original row objects', () => {
  function reverse(count) {
    let idReads = 0, sameCalls = 0;
    const tracked = value => ({ get id() { idReads++; return 'row-' + value; }, value });
    const original = Array.from({ length: count }, (_, i) => tracked(i));
    const current = original.slice();
    const next = Array.from({ length: count }, (_, i) => tracked(count - i - 1));
    assert.equal(reconcileTimelineRows(current, next, (old, row) => {
      sameCalls++;
      return old.value === row.value;
    }), true);
    for (let i = 0; i < count; i++) assert.equal(current[i], original[count - i - 1]);
    assert.ok(idReads <= count * 6, 'ID reads: ' + idReads);
    assert.ok(sameCalls <= count * 2, 'row comparisons: ' + sameCalls);
    return idReads;
  }
  assert.ok(reverse(2000) <= 2 * reverse(1000) + 4);
});

test('reordered duplicate IDs consume matching occurrences in original display order', () => {
  const first = { id: 'dup', body: 'same' }, second = { ...first };
  const middle = { id: 'm', body: 'm' }, tail = { id: 't', body: 't' };
  const current = [first, middle, second, tail];
  const same = (old, row) => old.body === row.body;
  reconcileTimelineRows(current, [tail, { ...first }, { ...second }, middle], same);
  assert.equal(current[1], first);
  assert.equal(current[2], second);

  // Removing one occurrence still keeps the first old duplicate, even when the last IDs match.
  const partial = [first, middle, second];
  reconcileTimelineRows(partial, [tail, { ...first }], same);
  assert.equal(partial[1], first);
});

test('a 135,000-row reversal with mixed insertion and removal preserves identity and bounds native mutations', () => {
  const count = 135000;
  const original = Array.from({ length: count }, (_, i) => ({ id: 'key-' + i }));
  const current = original.slice(), splices = [];
  const observed = new Proxy(current, {
    get(target, key, receiver) {
      if (key !== 'splice') return Reflect.get(target, key, receiver);
      return (at, remove, ...insert) => {
        splices.push({ shifted: target.length - at - remove, insert: insert.length });
        return target.splice(at, remove, ...insert);
      };
    }
  });
  const reversed = original.slice().reverse();
  assert.equal(reconcileTimelineRows(observed, reversed), true);
  assert.equal(current.length, count);
  assert.equal(splices.length, 0);
  for (let i = 0; i < count; i++) assert.equal(current[i], original[count - 1 - i]);

  const extra = Array.from({ length: 6000 }, (_, i) => ({ id: 'new-' + i }));
  const mixed = [extra[0], ...original.slice(0, 80000), ...extra.slice(1), ...original.slice(82000)];
  assert.equal(reconcileTimelineRows(observed, mixed), true);
  assert.ok(splices.length > 0);
  assert.ok(splices.every(s => s.insert <= 2048 && s.shifted === 0));
  assert.equal(current.length, mixed.length);
  for (let i = 0; i < mixed.length; i++) assert.equal(current[i], mixed[i]);
});
