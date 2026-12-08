// Tokennori 서비스 워커: 항상 네트워크를 먼저 쓰고, 끊겼을 때만 마지막으로 받은 응답을 보여 준다.
// 화면은 받은 지 오래된 값이면 경고를 띄우므로 오래된 숫자를 새 값처럼 보이게 하지 않는다.
importScripts('badge.js');
const CACHE = 'tokennori-v2';

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', event => {
  event.waitUntil(caches.keys()
    .then(keys => Promise.all(keys.filter(k => k.startsWith('tokennori-') && k !== CACHE).map(k => caches.delete(k))))
    .then(() => self.clients.claim()));
});

self.addEventListener('fetch', event => {
  const request = event.request;
  const url = new URL(request.url);
  if (request.method !== 'GET' || url.origin !== self.location.origin) return;
  // data.json?t=… 처럼 주소 뒤 값이 매번 달라도 같은 칸에 둔다.
  const key = url.pathname;
  event.respondWith(fetch(request).then(response => {
    if (response.ok) {
      const copy = response.clone();
      event.waitUntil(caches.open(CACHE).then(cache => cache.put(key, copy)));
    }
    return response;
  }).catch(() => caches.match(key).then(hit => hit || Response.error())));
});

async function pushBadge(message) {
  if (!self.navigator.setAppBadge && !self.navigator.clearAppBadge) return;
  let deadlines = message.urgent_until;
  // 시험 알림이나 이전 형식에는 배지 값이 없다. 이때만 같은 출처의 데이터를 확인한다.
  if (!Array.isArray(deadlines)) {
    try {
      const r = await fetch(new URL('data.json', self.registration.scope), {cache:'no-cache'});
      if (r.ok) deadlines = (await r.json()).urgent_until;
    } catch (_) { /* 비공개 화면에 연결할 수 없는 경우 */ }
  }
  await syncAppBadge(self.navigator, deadlines);
}

// 한도 알림: 수집기가 보낸 내용을 띄운다. 누르면 화면을 연다.
self.addEventListener('push', event => {
  let m = {title: 'Tokennori', body: '', tag: 'tokennori'};
  try { m = Object.assign(m, event.data.json()); } catch (e) { /* 내용이 없으면 기본 문구 */ }
  event.waitUntil(Promise.all([pushBadge(m), self.registration.showNotification(m.title, {body: m.body, tag: m.tag, renotify: true, icon: 'icon-192.png', badge: 'badge-96.png'})]));
});
self.addEventListener('notificationclick', event => {
  event.notification.close();
  event.waitUntil(self.clients.matchAll({type: 'window', includeUncontrolled: true}).then(list => {
    const open = list.find(c => c.url.startsWith(self.registration.scope));
    return open ? open.focus() : self.clients.openWindow(self.registration.scope);
  }));
});
