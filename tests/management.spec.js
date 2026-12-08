import {expect, test} from '@playwright/test';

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
  await expect(page.getByRole('alert')).toContainText('CPA 拒绝');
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

test('authorization dialog supports manual callback, device code, and toast feedback', async ({page}) => {
  let bpsState = 'unbound';
  const redirect = 'https://bps.openai.com/basispoints/extension/fixture/auth/callback';
  const respond = (route, json, status = 200) => route.fulfill({
    status, headers: {'x-cpa-version': '8.1.18'}, json,
  });
  await page.route(`**${management}/accounts?*`, (route) => respond(route, {
    page: 1, pages: 1, total: 1, bps_device_ready: true, bps_browser_ready: true,
    accounts: [{name: 'active.json', status: 'active', auth_index: 'fixture-index', bps: {state: bpsState}}],
  }));
  await page.route(`**${management}/bps/browser/start`, (route) => respond(route, {
    state: 'fixture-state', expires_in: 900,
    authorization_url: `https://auth.openai.com/oauth/authorize?redirect_uri=${encodeURIComponent(redirect)}`,
  }));
  await page.route(`**${management}/bps/browser/finish`, (route) => {
    const body = route.request().postDataJSON();
    expect(body.auth_index).toBe('fixture-index');
    expect(body.login).toBe('fixture-state');
    if (body.callback_url.includes('state=invalid')) return respond(route, {error: 'bps_browser_callback_invalid'}, 400);
    expect(body.callback_url).toBe(redirect + '?code=fixture-code&state=fixture-state');
    bpsState = 'disabled';
    return respond(route, {status: 'bound'});
  });
  await page.route(`**${management}/bps/start`, (route) => respond(route, {
    login: 'fixture-session', user_code: 'MOCK-CODE', verification_uri: 'https://auth.openai.com/device', interval: 1,
  }));
  await page.route(`**${management}/bps/poll`, (route) => {
    expect(route.request().postDataJSON()).toEqual({auth_index: 'fixture-index', login: 'fixture-session'});
    return respond(route, {status: 'bound'});
  });
  await login(page);
  await page.getByRole('button', {name: '授权', exact: true}).click();
  const dialog = page.getByRole('dialog', {name: 'BPS 授权'});
  await expect(dialog).toBeVisible();
  await dialog.getByRole('button', {name: '浏览器授权'}).click();
  await expect(dialog.getByRole('link', {name: '打开浏览器授权页面'})).toHaveAttribute('href', /auth.openai.com/);
  await dialog.getByLabel('回调 URL').fill(redirect + '?code=fixture-code&state=invalid');
  await dialog.getByRole('button', {name: '提交回调'}).click();
  await expect(dialog.getByRole('alert')).toContainText('回调 URL');
  await dialog.getByLabel('回调 URL').fill(redirect + '?code=fixture-code&state=fixture-state');
  await dialog.getByRole('button', {name: '提交回调'}).click();
  await expect(dialog).toBeHidden();
  await expect(page.getByText('BPS 账号授权完成。')).toBeVisible();
  await page.getByRole('button', {name: '重新授权'}).click();
  await dialog.getByRole('button', {name: '设备码授权'}).click();
  await expect(dialog.getByText('MOCK-CODE')).toBeVisible();
  await expect(dialog).toBeHidden();
});

test('settings route saves, copies, replaces, and removes persistent API keys', async ({page, context}) => {
  await context.grantPermissions(['clipboard-read', 'clipboard-write']);
  await login(page);
  await page.getByRole('link', {name: '设置', exact: true}).click();
  await expect(page).toHaveURL(/settings.html$/);
  await expect(page.getByRole('heading', {name: 'BPS 配置信息'})).toBeVisible();
  await expect(page.getByText('wss://bps.openai.com/basispoints/api/responses')).toBeVisible();
  await expect(page.getByText('自定义 OAuth')).toHaveCount(0);
  await page.getByRole('button', {name: '添加密钥'}).click();
  const dialog = page.getByRole('dialog', {name: '添加密钥'});
  await dialog.getByRole('button', {name: '生成密钥'}).click();
  const field = dialog.getByLabel('API 密钥');
  await expect(field).toHaveValue(/^cpa-bps-/);
  const generated = await field.inputValue();
  await dialog.getByRole('button', {name: '保存', exact: true}).click();
  await expect(page.getByText('已保存 API 密钥。')).toBeVisible();
  await page.reload();
  await page.getByLabel('管理密钥').fill(key);
  await page.getByRole('button', {name: '验证并连接'}).click();
  await page.getByRole('button', {name: '复制', exact: true}).click();
  await expect.poll(() => page.evaluate(() => navigator.clipboard.readText())).toBe(generated);
  await page.getByRole('button', {name: '编辑', exact: true}).click();
  const edit = page.getByRole('dialog', {name: '编辑密钥'});
  await expect(edit.getByLabel('API 密钥')).toHaveValue(generated);
  await edit.getByLabel('API 密钥').fill('cpa-bps-edited-fixture-key-123456789');
  await edit.getByRole('button', {name: '保存', exact: true}).click();
  await expect(edit).toBeHidden();
  await page.getByRole('button', {name: '删除', exact: true}).click();
  await page.getByRole('button', {name: '确认', exact: true}).click();
  await expect(page.getByText('暂无可管理的 API 密钥。')).toBeVisible();
});

test('settings displays native model candidates and persists manual mappings', async ({page}) => {
  let refresh = false;
  let expired = false;
  await page.route(`**${management}/accounts?*`, (route) => route.fulfill({
    status: 200, headers: {'x-cpa-version': '8.1.18'},
    json: {page: 1, pages: 1, total: 1, accounts: [
      {name: 'active.json', status: 'active', auth_index: 'fixture-index', bps: {state: 'disabled'}},
    ]},
  }));
  await page.route(`**${management}/models**`, (route) => {
    if (expired) return route.fulfill({
      status: 401, headers: {'x-cpa-version': '8.1.18'}, json: {error: 'bps_native_models_denied'},
    });
    refresh ||= route.request().method() === 'POST';
    return route.fulfill({
      status: 200, headers: {'x-cpa-version': '8.1.18'},
      json: {catalog: refresh ? {fetched_at: '2026-12-08T00:00:00Z', models: [{id: 'native-fixture', efforts: ['high']}]} : null},
    });
  });
  await login(page);
  await page.getByRole('link', {name: '设置', exact: true}).click();
  await page.getByRole('button', {name: '从 Codex 获取'}).click();
  await expect(page.locator('#models')).toContainText('native-fixture');
  expired = true;
  await page.getByRole('button', {name: '从 Codex 获取'}).click();
  await expect(page.getByRole('alert')).toContainText('原生 Codex 拒绝');
  await expect(page.getByLabel('管理密钥')).toBeHidden();
  await expect(page.locator('#models')).toContainText('native-fixture');
  await page.getByRole('button', {name: '添加模型映射'}).click();
  await page.getByLabel('客户端模型 ID').fill('fixture-alias');
  await page.getByLabel('上游模型 ID').fill('native-fixture');
  await page.getByRole('button', {name: '添加思考强度映射'}).click();
  await page.getByLabel('请求思考强度').fill('xhigh');
  await page.getByLabel('上游思考强度').fill('high');
  await page.getByRole('button', {name: '保存映射'}).click();
  await expect(page.getByText('已保存映射。')).toBeVisible();
  await expect.poll(async () => {
    const response = await page.request.get(base + management + '/setup', {headers: {Authorization: `Bearer ${key}`}});
    return (await response.json()).model_mappings;
  }).toEqual({'fixture-alias': 'native-fixture'});
  await page.getByRole('button', {name: '移除', exact: true}).first().click();
  await page.getByRole('button', {name: '移除', exact: true}).first().click();
  await page.getByRole('button', {name: '保存映射'}).click();
});
