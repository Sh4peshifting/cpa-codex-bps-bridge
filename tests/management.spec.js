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
