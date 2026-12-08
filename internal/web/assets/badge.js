// 만료 시각은 수집 시점의 위험 한도마다 하나씩 있다. 과거 형식의 데이터는 건너뛴다.
async function syncAppBadge(nav, deadlines, now = Math.floor(Date.now() / 1000)) {
  if (!Array.isArray(deadlines)) return;
  const count = deadlines.filter(until => until > now).length;
  try {
    if (count) await nav.setAppBadge?.(count);
    else await nav.clearAppBadge?.();
  } catch (_) { /* 권한이 없어도 화면과 알림은 계속 쓴다. */ }
}
