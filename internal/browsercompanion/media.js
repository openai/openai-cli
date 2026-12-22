'use strict';

// Pin uploads to one connection. Never retry a send on another connection,
// including when the browser still has the same localhost origin.
function openMediaChannel(token, proof) {
  const failure = () => new Error('The local connection ended. Reopen this page from the CLI.');
  if (!token || !proof) {
    const unavailable = () => { throw failure(); };
    return {ready:unavailable, check:unavailable, send:unavailable};
  }
  const socket = new WebSocket('ws://' + location.host + '/media');
  let pending;
  let canceledReceipts = 0;
  const opened = new Promise((resolve, reject) => {
    const timeout = setTimeout(() => socket.close(), 10000);
    socket.onopen = () => socket.send(token);
    socket.onclose = () => {
      clearTimeout(timeout);
      reject(failure());
      pending?.reject(failure());
    };
    socket.onmessage = ({data}) => {
      clearTimeout(timeout);
      if (data !== proof) {
        socket.close();
        reject(failure());
        return;
      }
      socket.onmessage = ({data}) => {
        // The CLI replies in send order, including for a canceled session.
        if (canceledReceipts) { canceledReceipts--; return; }
        const receipt = pending;
        pending = null;
        if (!receipt) return socket.close();
        if (data === 'ok') receipt.resolve();
        else receipt.reject(new Error('Could not send media. Check the input and reopen the page from the CLI.'));
      };
      resolve();
    };
  });
  // The user may leave the page idle until after the CLI has stopped.
  opened.catch(() => {});
  function check() {
    if (socket.readyState !== WebSocket.OPEN) throw failure();
  }
  async function ready() {
    await opened;
    check();
  }
  async function send(header, data, signal) {
    await ready();
    signal?.throwIfAborted();
    if (pending) throw failure();
    // Cancel this wait only. Session cleanup still needs the verified socket.
    let receipt;
    const abort = () => {
      if (pending !== receipt) return;
      pending = null;
      canceledReceipts++;
      receipt.reject(signal.reason);
    };
    signal?.addEventListener('abort', abort, {once:true});
    try {
      await new Promise((resolve, reject) => {
        receipt = {resolve, reject};
        pending = receipt;
        socket.send(header);
        socket.send(data);
      });
    } finally {
      signal?.removeEventListener('abort', abort);
    }
  }
  // Allow the page's existing stop handler to send its keepalive first.
  window.addEventListener('pagehide', () => setTimeout(() => socket.close(), 0));
  return {ready, check, send};
}
