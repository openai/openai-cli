'use strict';
const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

function fixture() {
  const sockets = [];
  class WebSocket {
    static OPEN = 1;
    constructor() { sockets.push(this); this.sent = []; }
    open() { this.readyState = 1; this.onopen(); }
    send(value) { this.sent.push(value); }
    close() { this.readyState = 3; this.onclose(); }
    receive(data) { this.onmessage({data}); }
  }
  const context = {WebSocket, location:{host:'test.localhost:1234'}, window:{addEventListener(){}}, setTimeout, clearTimeout};
  vm.runInNewContext(fs.readFileSync(path.join(__dirname,'media.js'),'utf8'), context);
  const channel = context.openMediaChannel('client','server');
  sockets[0].open();
  return {sockets, channel, socket:sockets[0]};
}

test('a listener without the server credential receives no media', async () => {
  const {socket, channel} = fixture();
  const sending = channel.send('metadata','image');
  socket.receive('client');
  await assert.rejects(sending, /Reopen/);
  assert.deepEqual(socket.sent, ['client']);
});

test('a closed connection cannot be replaced between selection and send', async () => {
  const {sockets, socket, channel} = fixture();
  socket.receive('server');
  await channel.ready();
  socket.close();
  await assert.rejects(channel.send('metadata','audio'), /Reopen/);
  assert.equal(sockets.length, 1);
  assert.deepEqual(socket.sent, ['client']);
});

test('each upload waits for a receipt and a lost receipt never causes a retry', async () => {
  const {socket, sockets, channel} = fixture();
  socket.receive('server');
  const first = channel.send('one','audio');
  await new Promise(resolve => setImmediate(resolve));
  socket.receive('ok');
  await first;
  const second = channel.send('two','more');
  await new Promise(resolve => setImmediate(resolve));
  socket.close();
  await assert.rejects(second, /Reopen/);
  assert.deepEqual(socket.sent,['client','one','audio','two','more']);
  assert.equal(sockets.length,1);
});

test('canceling an upload releases the pending receipt without retrying', async () => {
  const {socket, sockets, channel} = fixture();
  socket.receive('server');
  const controller = new AbortController();
  const sending = channel.send('one', 'audio', controller.signal);
  await new Promise(resolve => setImmediate(resolve));
  controller.abort();
  await assert.rejects(sending, {name:'AbortError'});
  channel.check();
  socket.receive('ok');
  channel.check();
  assert.equal(sockets.length, 1);
  assert.deepEqual(socket.sent, ['client', 'one', 'audio']);
});
