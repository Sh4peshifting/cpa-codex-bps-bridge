import {expect, test} from '@playwright/test';
import {createHash} from 'node:crypto';
import {readdirSync, readFileSync} from 'node:fs';
import {join} from 'node:path';

const base = process.env.CPA_TEST_BASE;
const key = process.env.CPA_TEST_MANAGEMENT_KEY;
const id = 'cpa-codex-bps-bridge';
const resource = `/v0/resource/plugins/${id}/index.html`;
const management = `/v0/management/plugins/${id}`;

test.beforeAll(() => {
  if (!base || !key) throw new Error('Start the CPA integration harness with --browser');
});

async function login(page) {
  await page.goto(base + resource);
  await page.getByLabel('管理密钥').fill(key);
  await page.getByRole('button', {name: '验证并连接'}).click();
}

test('manual login, file paging, filtering, and a rejected key', async ({page}) => {
  await page.goto(base + resource);
  await page.getByLabel('管理密钥').fill('wrong-fixture-value');
  await page.getByRole('button', {name: '验证并连接'}).click();
  await expect(page.getByRole('status')).toContainText('CPA 拒绝');
  await login(page);
  await expect(page.getByText('active.json', {exact: true})).toBeVisible();
  await page.getByRole('button', {name: '下一页'}).click();
  await expect(page.getByText('disabled.json', {exact: true})).toBeVisible();
  await page.getByLabel('文件名').fill('SECOND');
  await page.getByRole('button', {name: '查询'}).click();
  await expect(page.getByText('second.json', {exact: true})).toBeVisible();
  await expect(page.getByRole('button', {name: '下一页'})).toBeDisabled();
  await page.getByLabel('文件名').fill('no-result');
  await page.getByRole('button', {name: '查询'}).click();
  await expect(page.getByText('没有符合条件的 Codex 认证文件。')).toBeVisible();
});

test('official panel login and iframe themes and bounds at desktop and mobile widths', async ({page}) => {
  await page.goto(base + '/management.html');
  await page.locator('input[name="cpa-management-key"]').fill(key);
  await page.getByText(/^(Remember password|记住密码)$/i).click();
  await page.locator('button[type=submit]').click();
  await expect.poll(() => page.evaluate(() => localStorage.getItem('isLoggedIn'))).toBe('true');
  await expect(page.locator('.main-header')).toBeVisible();

  const links = page.getByRole('link', {name: 'CPA Codex BPS Bridge', exact: true});
  await links.first().click();
  await expect(page).toHaveURL(new RegExp(`#/plugin-pages/${id}/0$`));

  const frame = page.frameLocator(`iframe[src*="${id}"]`);
  await expect(frame.getByText('active.json', {exact: true})).toBeVisible();
  await expect(frame.getByLabel('管理密钥')).toBeHidden();

  for (const viewport of [{width: 1280, height: 850}, {width: 360, height: 760}]) {
    await page.setViewportSize(viewport);
    for (const theme of ['dark', 'white', 'light']) {
      await page.evaluate((value) => {
        if (value === 'light') document.documentElement.removeAttribute('data-theme');
        else document.documentElement.dataset.theme = value;
      }, theme);
      await expect(frame.locator('html')).toHaveAttribute('data-theme', theme);
      await expect.poll(async () => {
        const header = await page.locator('.main-header').boundingBox();
        const heading = await frame.getByRole('heading', {level: 1}).boundingBox();
        const actions = await page.locator('.main-header .header-actions').boundingBox();
        const headerBottom = Math.max(header.y + header.height, actions.y + actions.height);
        return {
          width: viewport.width,
          theme,
          overlap: Math.max(0, Math.round(headerBottom - heading.y)),
          overflow: Math.max(0, Math.round(heading.x + heading.width - viewport.width)),
        };
      }).toEqual({width: viewport.width, theme, overlap: 0, overflow: 0});
      expect(await frame.locator('html').evaluate((element) => (
        element.scrollWidth <= element.clientWidth
      ))).toBe(true);
    }
  }
  await page.reload();
  await expect(frame.getByText('active.json', {exact: true})).toBeVisible();
  const separate = await page.context().newPage();
  await separate.goto(base + resource);
  await expect(separate.getByText('active.json', {exact: true})).toBeVisible();

  await page.setViewportSize({width: 1280, height: 850});
  await page.goto(base + '/management.html#/plugins');
  for (const size of [2, 1]) {
    await page.getByRole('button', {name: 'Edit config', exact: true}).click();
    await page.getByLabel('page-size', {exact: true}).fill(String(size));
    await page.getByRole('button', {name: 'Save', exact: true}).click();
    await expect(page.getByLabel('page-size', {exact: true})).toBeHidden();
    await expect.poll(async () => {
      const response = await page.request.get(base + management + '/status', {
        headers: {Authorization: `Bearer ${key}`},
      });
      return (await response.json()).page_size;
    }).toBe(size);
  }

  await page.evaluate(() => localStorage.removeItem('isLoggedIn'));
  await expect(separate.getByLabel('管理密钥')).toBeVisible();
  await expect(separate.getByText('active.json', {exact: true})).toBeHidden();
});

test('Access redirect and HTML responses require session recovery without following redirects', async ({page, context}) => {
  await context.addCookies([{
    name: 'fixture_access', value: 'synthetic-session', url: base, httpOnly: true,
  }]);
  let receivedCookie = false;
  await page.route(`**${management}/status`, async (route) => {
    receivedCookie = (await route.request().allHeaders()).cookie?.includes('fixture_access=') ?? false;
    await route.continue();
  });
  await login(page);
  await expect(page.getByText('active.json', {exact: true})).toBeVisible();
  expect(receivedCookie).toBe(true);

  let redirectReached = false;
  await page.route('https://access.example.invalid/**', async (route) => {
    redirectReached = true;
    await route.abort();
  });
  await page.route(`**${management}/accounts?*`, (route) => route.fulfill({
    status: 302, headers: {location: 'https://access.example.invalid/login'},
  }));
  await page.getByRole('button', {name: '刷新'}).click();
  await expect(page.getByRole('button', {name: '重新登录 Cloudflare Access'})).toBeVisible();
  await expect(page.getByText('active.json', {exact: true})).toBeHidden();
  expect(redirectReached).toBe(false);

  await page.route(`**${management}/status`, (route) => route.fulfill({
    status: 200, contentType: 'text/html', body: '<html><title>Access login</title></html>',
  }));
  await login(page);
  await expect(page.getByRole('button', {name: '重新登录 Cloudflare Access'})).toBeVisible();
});

test('shows a newly configured BPS account and completes a device binding', async ({page}) => {
  let configured = false;
  let bpsState = 'unbound';
  const respond = (route, json) => route.fulfill({
    status: 200, headers: {'x-cpa-version': '8.1.15'}, json,
  });
  await page.route(`**${management}/accounts?*`, (route) => respond(route, {
    page: 1, pages: 1, total: 1, bps_configured: configured,
    accounts: [{
      name: 'active.json', status: 'active', auth_index: 'fixture-index', bps: {state: bpsState},
    }],
  }));
  await page.route(`**${management}/bps/start`, (route) => {
    expect(route.request().postDataJSON()).toEqual({auth_index: 'fixture-index'});
    return respond(route, {
      login: 'fixture-session', user_code: 'MOCK-CODE',
      verification_uri: 'https://auth.example.invalid/device', interval: 1,
    });
  });
  await page.route(`**${management}/bps/poll`, (route) => {
    expect(route.request().postDataJSON()).toEqual({auth_index: 'fixture-index', login: 'fixture-session'});
    bpsState = 'disabled';
    return respond(route, {status: 'bound', enabled: false});
  });
  await page.route(`**${management}/bps/toggle`, (route) => {
    expect(route.request().postDataJSON()).toEqual({auth_index: 'fixture-index', enabled: true});
    bpsState = 'enabled';
    return respond(route, {enabled: true});
  });
  await login(page);
  await expect(page.getByText('active.json', {exact: true})).toBeVisible();
  await expect(page.getByRole('button', {name: '授权', exact: true})).toBeHidden();
  configured = true;
  await page.getByRole('button', {name: '刷新'}).click();
  await page.getByRole('button', {name: '授权', exact: true}).click();
  await expect(page.getByText('MOCK-CODE', {exact: true})).toBeVisible();
  await expect(page.getByRole('link', {name: '打开授权页面'}))
    .toHaveAttribute('href', 'https://auth.example.invalid/device');
  await expect(page.getByText('已授权，未启用', {exact: true})).toBeVisible();
  await page.getByRole('button', {name: '启用', exact: true}).click();
  await expect(page.getByText('已启用', {exact: true})).toBeVisible();
});

test('first-run setup in installed CPA validates JWT and streams through the real caller route', async ({page, request}) => {
  const upstream = process.env.CPA_TEST_SETUP_ORIGIN;
  test.skip(!upstream, 'Requires the signed loopback OAuth and WebSocket services');
  test.setTimeout(100_000);
  const admin = {Authorization: `Bearer ${key}`};
  const configPath = base + management + '/config';
  const prior = await (await request.get(configPath, {headers: admin})).json();
  expect(prior.store['source-url']).toBe('https://fixture.example.invalid/registry.json');
  expect(prior['bps-models']).toBeUndefined();
  expect((await request.get(base + management + '/setup')).status()).toBe(401);
  expect((await request.post(base + management + '/setup/key', {data: {}})).status()).toBe(401);

  await login(page);
  await expect(page.locator('#setup')).toHaveJSProperty('open', false);
  await expect(page.locator('#oauth-hint')).toContainText('OAuth 配置尚未就绪');
  await expect(page.locator('#generate-key')).toBeHidden();
  await page.locator('#setup summary').click();
  await page.getByLabel('OAuth 预设').selectOption('codex-manager-bps');
  await expect(page.getByLabel('OAuth Client ID')).toHaveValue('app_fnr0pYvVwwFDocDumLG3H2Bp');
  await expect(page.getByLabel('Token 交换地址')).toHaveValue('https://auth.openai.com/oauth/token?unified=true');
  await expect(page.getByLabel('BPS WebSocket 地址', {exact: true})).toHaveValue('wss://bps.openai.com/basispoints/api/responses');
  await expect(page.getByLabel('签名公钥地址（JWKS）')).toBeHidden();
  await expect(page.getByLabel('预期 Audience')).toBeHidden();
  await page.getByLabel('OAuth 预设').selectOption('bps-device');
  await expect(page.locator('#setup-missing')).toContainText('签名公钥地址');
  for (const [name, value] of Object.entries({
    'bps-client-id': 'client-fixture', 'bps-audience': 'audience-fixture',
    'bps-device-url': `${upstream}/device`, 'bps-device-poll-url': `${upstream}/poll`,
    'bps-device-verification-url': `${upstream}/verify`, 'bps-oauth-redirect-url': `${upstream}/callback`,
    'bps-token-url': `${upstream}/token?unified=true`, 'bps-oauth-issuer': upstream, 'bps-jwks-url': `${upstream}/jwks`,
  })) await page.locator(`#${name}`).fill(value);

  let saves = 0;
  await page.route(configPath, async (route) => {
    if (route.request().method() !== 'PATCH') return route.continue();
    const patch = route.request().postDataJSON();
    expect(patch['bps-key-sha256']).toBeUndefined();
    expect(patch['bps-models']).toEqual([]);
    expect(patch['bps-enabled']).toBe(false);
    expect(patch['bps-websocket-url']).toBe('');
    expect(patch.store).toBeUndefined();
    if (++saves !== 1) return route.continue();
    // CPA accepts the write. The actual plugin rejects reconfigure and keeps the old revision.
    return route.continue({postData: JSON.stringify({...patch, 'bps-device-url': 'invalid-reload-fixture'})});
  });
  await page.getByRole('button', {name: '保存并验证生效'}).click();
  await expect(page.locator('#setup-result')).toContainText('配置已保存，但 CPA 未报告新配置生效', {timeout: 15_000});
  expect((await (await request.get(configPath, {headers: admin})).json())['bps-device-url']).toBe('invalid-reload-fixture');
  await expect(page.getByRole('button', {name: '授权', exact: true})).toHaveCount(0);
  await page.getByRole('button', {name: '保存并验证生效'}).click();
  await expect(page.locator('#setup-result')).toContainText('配置已生效', {timeout: 12_000});
  await page.unroute(configPath);
  const runtime = await (await request.get(base + management + '/setup', {headers: admin})).json();
  expect(runtime.key_configured).toBe(false);
  expect(runtime.forwarding_missing).toEqual(['bps-key-sha256', 'bps-models', 'bps-websocket-url']);

  const account = page.getByRole('row').filter({hasText: 'active.json'});
  const authorize = async ({beforeApproval} = {}) => {
    await account.getByRole('button', {name: '授权', exact: true}).click();
    await expect(page.getByRole('link', {name: '打开授权页面'})).toHaveAttribute('href', upstream + '/verify');
    await beforeApproval?.();
    const opened = page.waitForEvent('popup');
    await page.getByRole('link', {name: '打开授权页面'}).click();
    const verification = await opened;
    await verification.getByLabel('Device code').fill(await page.locator('#device-code').textContent());
    await verification.getByRole('button', {name: 'Authorize test account'}).click();
    await expect(verification.getByText('Test account authorized')).toBeVisible();
    await verification.close();
  };
  await authorize({beforeApproval: async () => {
    const poll = await page.waitForResponse((response) => response.url().endsWith(management + '/bps/poll'));
    expect(poll.status()).toBe(200);
    expect((await poll.json()).status).toBe('pending');
  }});
  await expect(page.locator('#message')).toContainText('无法从服务方取得 BPS 凭据', {timeout: 25_000});
  await expect(account.getByText('未授权', {exact: true})).toBeVisible();
  for (const result of ['BPS 凭据验证失败', 'BPS 凭据验证失败', 'BPS 凭据已过期', '与选定的 Codex 文件不匹配']) {
    await authorize();
    await expect(page.locator('#message')).toContainText(result, {timeout: 20_000});
    await expect(account.getByText('未授权', {exact: true})).toBeVisible();
    expect(readdirSync(process.env.CPA_TEST_AUTH_DIR).some((name) => name.startsWith('cpa-bps-'))).toBe(false);
  }
  await authorize();
  await expect(account.getByText('已授权，未启用', {exact: true})).toBeVisible({timeout: 10_000});
  const directory = process.env.CPA_TEST_AUTH_DIR;
  const [credential] = readdirSync(directory).filter((name) => name.startsWith('cpa-bps-'));
  const proof = () => JSON.parse(readFileSync(join(directory, credential), 'utf8'));
  const authorized = proof();
  expect(authorized.websocket_endpoint).toBe('');
  await expect(page.getByLabel('允许的模型')).toBeHidden();
  await page.getByRole('button', {name: '生成专用 CPA Key'}).click();
  await expect(page.locator('#generated-key')).toBeVisible();
  const bpsKey = await page.locator('#generated-key').inputValue();
  const digest = createHash('sha256').update(bpsKey).digest('hex');
  await page.getByRole('button', {name: '隐藏 Key'}).click();
  await expect(page.locator('#generated-key')).toHaveValue('');
  await page.getByLabel('允许的模型').fill('fixture');
  const endpoint = upstream.replace(/^https:/, 'wss:') + '/responses';
  await page.getByLabel('获准的 BPS WebSocket 地址').fill(endpoint);
  await page.getByRole('button', {name: '保存并启用转发'}).click();
  await expect(page.locator('#forward-result')).toContainText('配置已生效，账号已启用', {timeout: 12_000});
  await expect(account.getByText('已启用', {exact: true})).toBeVisible({timeout: 10_000});
  expect(proof().access_token === authorized.access_token, 'forwarding setup must keep the verified token').toBe(true);
  expect(proof().websocket_endpoint).toBe(endpoint);
  const saved = await (await request.get(configPath, {headers: admin})).json();
  expect(saved.store).toEqual(prior.store);
  expect(saved['local-option']).toBe(prior['local-option']);
  expect(saved['page-size']).toBe(prior['page-size']);
  expect(saved['bps-key-sha256']).toBe(digest);
  expect(JSON.stringify(saved).includes(bpsKey)).toBe(false);

  const ordinaryKey = process.env.CPA_TEST_ORDINARY_KEY;
  const native = await request.post(base + '/v1/responses', {headers: {Authorization: `Bearer ${ordinaryKey}`},
    data: {model: 'fixture', input: 'ordinary fixture', stream: true}});
  expect(native.ok()).toBe(true);
  expect(await native.text()).toContain('native-stream-fixture');

  let testRequests = 0;
  page.on('request', (req) => {
    if (req.method() === 'POST' && req.url() === base + '/v1/responses') testRequests++;
  });
  await page.getByLabel('专用 CPA Key', {exact: true}).fill(ordinaryKey);
  await page.getByRole('button', {name: '发送 SSE 测试'}).click();
  await expect(page.locator('#test-result')).toContainText('专用 Key 或 BPS 模型不可用');
  expect(testRequests).toBe(0);
  await page.getByRole('button', {name: '发送 SSE 测试'}).click();
  await expect(page.locator('#test-output')).toHaveText('bps-stream-fixture');
  await expect(page.locator('#test-result')).toHaveText('测试完成。');
  expect(testRequests).toBe(1);

  await login(page);
  await expect(page.locator('#generated-key')).toHaveValue('');
  await page.getByLabel('专用 CPA Key', {exact: true}).fill(bpsKey);
  await page.getByRole('button', {name: '发送 SSE 测试'}).click();
  await expect(page.locator('#test-result')).toHaveText('测试完成。');
  const reasoning = await request.post(base + '/v1/responses', {headers: {Authorization: `Bearer ${bpsKey}`},
    data: {model: 'fixture', input: 'reasoning fixture', stream: false, reasoning: {effort: 'high'}, include: ['reasoning.encrypted_content']}});
  expect(reasoning.ok()).toBe(true);
  expect((await reasoning.json()).output[0]).toEqual({type: 'reasoning', id: 'rs_fixture', summary: [], encrypted_content: 'opaque-fixture'});
  await page.getByLabel('专用 CPA Key', {exact: true}).fill(bpsKey);
  await page.getByLabel('测试提示词').fill('empty fixture');
  await page.getByRole('button', {name: '发送 SSE 测试'}).click();
  await expect(page.locator('#test-result')).toContainText('没有返回非空文本');
  await page.getByLabel('专用 CPA Key', {exact: true}).fill(bpsKey);
  await page.getByLabel('测试提示词').fill('failure fixture');
  await page.getByRole('button', {name: '发送 SSE 测试'}).click();
  await expect(page.locator('#test-result')).toContainText('测试失败。');
});

test('browser OAuth uses the registered CPA callback and binds a verified credential', async ({page, context, request}) => {
  test.skip(process.env.CPA_TEST_BROWSER_OAUTH !== '1');
  const origin = process.env.CPA_TEST_SETUP_ORIGIN;
  const authDir = process.env.CPA_TEST_AUTH_DIR;
  const redirect = base + resource.replace('/index.html', '/oauth-callback.html');
  const headers = {Authorization: `Bearer ${key}`};
  const options = {
    'bps-client-id': 'client-fixture',
    'bps-token-url': `${origin}/browser-token`,
    'bps-verification-mode': 'introspection',
    'bps-introspection-url': `${origin}/introspect`,
    'bps-audience': 'audience-fixture',
    'bps-browser-authorize-url': `${origin}/authorize`,
    'bps-browser-redirect-url': redirect,
  };
  const saved = await request.patch(base + management + '/config', {headers, data: options});
  expect(saved.ok()).toBeTruthy();
  await expect.poll(async () => (await (await request.get(base + management + '/accounts', {headers})).json()).bps_browser_ready).toBe(true);
  const data = await (await request.get(base + management + '/accounts', {headers})).json();
  expect(data.bps_device_ready).toBe(false);
  const authIndex = data.accounts[0].auth_index;

  await login(page);
  await page.getByRole('button', {name: '浏览器授权', exact: true}).click();
  const authorize = page.getByRole('link', {name: '打开浏览器授权页面'});
  await expect(authorize).toBeVisible();
  const state = new URL(await authorize.getAttribute('href')).searchParams.get('state');
  const finish = (login) => request.post(base + management + '/bps/browser/finish',
    {headers, data: {auth_index: authIndex, login, code: 'wrong-fixture-code'}});
  expect((await finish('wrong-state')).status()).toBe(404);
  expect(readdirSync(authDir).filter((name) => name.startsWith('cpa-bps-'))).toEqual([]);
  const [service] = await Promise.all([context.waitForEvent('page'), authorize.click()]);
  await service.getByRole('link', {name: 'Confirm browser authorization'}).click();
  await expect(service.getByRole('status')).toContainText('服务方已返回授权结果');
  await expect(service).toHaveURL(redirect);
  await expect(page.getByRole('button', {name: '生成专用 CPA Key', exact: true})).toBeVisible();
  await expect.poll(() => readdirSync(authDir).filter((name) => name.startsWith('cpa-bps-')).length).toBe(1);
  const filename = readdirSync(authDir).find((name) => name.startsWith('cpa-bps-'));
  const savedAuth = JSON.parse(readFileSync(join(authDir, filename), 'utf-8'));
  expect(savedAuth.identity).toMatchObject({account_id: 'account-fixture', user_id: 'user-fixture', workspace_id: 'workspace-fixture'});
  expect(savedAuth.disabled).toBe(true);
  expect((await finish(state)).status()).toBe(404);
});
