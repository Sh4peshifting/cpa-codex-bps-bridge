const query = new URLSearchParams(window.location.search);
window.history.replaceState(null, '', window.location.pathname);
const status = document.getElementById('callback-status');
const states = query.getAll('state');
const codes = query.getAll('code');
const denied = query.has('error');
if (states.length !== 1 || !/^[A-Z2-7]{26,64}$/.test(states[0]) ||
    (!denied && (codes.length !== 1 || !codes[0] || codes[0].length > 4096))) {
  status.textContent = '授权回调无效。请返回 CPA 并重新开始授权。';
} else {
  const channel = new BroadcastChannel(`cpa-bps-oauth:${states[0]}`);
  channel.postMessage({state: states[0], code: denied ? '' : codes[0], denied});
  channel.close();
  status.textContent = '服务方已返回授权结果，请回到发起授权的 CPA 插件页确认绑定状态。';
}
