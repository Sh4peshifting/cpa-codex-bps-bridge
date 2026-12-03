import assert from 'node:assert/strict';
import {test} from 'node:test';
import {rememberedKey} from '../internal/bridge/web/session.js';

test('uses only v2 remembered auth for the current CPA instance', () => {
  const location = new URL('https://cpa.example.invalid:2443/v0/resource/plugins/test/index.html');
  const salt = Buffer.from(`cli-proxy-api-webui::secure-storage|${location.host}`);
  function storage(base, rememberPassword, login = 'true', prefix = 'enc::v2::') {
    const body = Buffer.from(JSON.stringify({
      state: {apiBase: base, rememberPassword, managementKey: ' fixture-value '},
      version: 0,
    }));
    const encoded = body.map((byte, i) => byte ^ salt[i % salt.length]).toString('base64');
    const values = new Map([['cli-proxy-auth', prefix + encoded], ['isLoggedIn', login]]);
    return {getItem: (key) => values.get(key)};
  }
  assert.equal(rememberedKey(storage(location.origin, true), location), 'fixture-value');
  for (const base of ['https://else.example.invalid', location.origin + '/different',
    'http://cpa.example.invalid:2443', location.origin + '?other=1',
    location.origin.replace('://', '://name@')]) {
    assert.equal(rememberedKey(storage(base, true), location), '');
  }
  assert.equal(rememberedKey(storage(location.origin, false), location), '');
  assert.equal(rememberedKey(storage(location.origin, true, 'false'), location), '');
  assert.equal(rememberedKey(storage(location.origin, true, 'true', 'enc::v1::'), location), '');
  assert.equal(rememberedKey({getItem() { throw new Error('denied'); }}, location), '');
});
