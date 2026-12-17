(() => {
  'use strict';
  if (window !== top || location.origin !== ORIGIN || window.TapSkipNative) return false;
  const connect = event => {
    if (event.data !== TICKET || !event.isTrusted || event.ports.length !== 1) return;
    window.removeEventListener('message', connect);
    const channel = event.ports[0];
    const send = value => channel.postMessage(value);
    let requested = false;
    let receive = null;
    let inputReady = false;
    const input = (id, token, event) => {
      const release = event && typeof event === 'object' && event.action === 'release';
      if (!inputReady || !id || !event || typeof event !== 'object') return false;
      if (!release && (typeof token !== 'string' || !token)) return false;
      if (!release && (!navigator.onLine || document.hidden || !document.hasFocus())) return false;
      try {
        channel.postMessage('sys:' + JSON.stringify({id, token, event}));
        return true;
      } catch (_) { return false; }
    };
    const install = ready => {
      inputReady = ready;
      Object.defineProperty(window, 'TapSkipNative', {
        configurable: true,
        value: Object.freeze({startShare, stopShare, supportsAVC: true, ...(ready ? {input} : {})}),
      });
    };
    const stopShare = () => {
      receive = null;
      send('stop');
    };
    const startShare = (preferAVC = false) => {
      if (requested) return;
      if (!navigator.userActivation?.isActive || document.hidden || !document.hasFocus() ||
          !navigator.onLine || typeof window.tapSkipFrame !== 'function') {
        window.tapSkipEnded?.('请在前台点击分享');
        return;
      }
      requested = true;
      receive = window.tapSkipFrame;
      send(preferAVC === true ? 'start:avc' : 'start');
    };
    channel.onmessage = ({data}) => {
      if (data.startsWith('end:')) {
        requested = false;
        receive = null;
        window.tapSkipEnded?.(data.slice(4));
      } else if (data.startsWith('input-ready:')) {
        const next = data.endsWith(':1');
        if (next !== inputReady) {
          install(next);
          window.dispatchEvent(new Event('tapskipinput'));
        }
      } else if (/^[123]:/.test(data)) {
        if (!requested || !receive || document.hidden || !document.hasFocus() || !navigator.onLine ||
            receive !== window.tapSkipFrame) {
          stopShare();
          return;
        }
        try {
          const codec = Number(data[0]);
          receive(data.slice(2), codec);
          send(codec === 1 ? 'ack' : 'ack:avc');
        } catch (_) { stopShare(); }
      }
    };
    window.addEventListener('pagehide', stopShare);
    window.addEventListener('offline', stopShare);
    setInterval(() => {
      if (!document.hidden) send('input-status');
    }, 1500);
    setInterval(() => {
      if (!requested) return;
      if (!navigator.onLine || !receive || receive !== window.tapSkipFrame) stopShare();
      else if (!document.hidden) send('alive');
    }, 1000);
    install(false);
    window.dispatchEvent(new Event('tapskipnative'));
  };
  window.addEventListener('message', connect);
  return true;
})()
