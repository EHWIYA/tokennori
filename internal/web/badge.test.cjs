const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

test('숫자 설정, 만료 후 해제, 미지원 및 권한 거부', async () => {
  const context = vm.createContext({});
  vm.runInContext(fs.readFileSync(path.join(__dirname, 'assets/badge.js'), 'utf8'), context);
  const calls = [];
  const nav = {setAppBadge: n => calls.push(n), clearAppBadge: () => calls.push('clear')};
  await context.syncAppBadge(nav, [101, 102, 100], 100);
  await context.syncAppBadge(nav, [101, 102], 102);
  await context.syncAppBadge(nav, undefined, 100);
  assert.deepEqual(calls, [2, 'clear']);
  await context.syncAppBadge({}, [], 100);
  await context.syncAppBadge({setAppBadge: async () => {throw Error('거부');}}, [101], 100);
});

test('푸시의 유효한 한도만 세고 배지 거부 시에도 알림을 띄운다', async () => {
  const events = {};
  const calls = [];
  const self = {
    navigator: {
      setAppBadge(n) { calls.push(n); throw Error('거부'); },
      clearAppBadge() { calls.push('clear'); }
    },
    registration: {
      scope: 'https://demo.example/',
      showNotification(title) { calls.push(title); }
    },
    addEventListener(name, fn) { events[name] = fn; }
  };
  const context = vm.createContext({self, URL, fetch: async () =>
    ({ok:true, json:async () => ({urgent_until:[]})})});
  const loadScript = name => vm.runInContext(
    fs.readFileSync(path.join(__dirname, 'assets', name), 'utf8'), context);
  context.importScripts = loadScript;
  loadScript('sw.js');
  async function receive(message) {
    let finished;
    events.push({data:{json:() => message}, waitUntil(promise) { finished = promise; }});
    await finished;
  }
  const now = Math.floor(Date.now() / 1000);
  await receive({title:'한도', urgent_until:[now-1, now+120]});
  await receive({title:'시험'});
  assert.deepEqual(calls, [1, '한도', '시험', 'clear']);
});
