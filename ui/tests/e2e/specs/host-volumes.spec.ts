import { APIRequestContext, expect, Page, test } from '@playwright/test';

// Synthetic fixtures served by the fake API in host_volumes_browser_test.go.
const nodeA = 'aaaaaaaa-1111-2222-3333-444444444444';
const nodeB = 'bbbbbbbb-1111-2222-3333-444444444444';
const volumeA = '11111111-aaaa-bbbb-cccc-000000000001';
const volumeB = '22222222-aaaa-bbbb-cccc-000000000002';
const allocation = 'dddddddd-1111-2222-3333-444444444444';
const registered = '55555555-aaaa-bbbb-cccc-000000000005';
const inUse = '66666666-aaaa-bbbb-cccc-000000000006';
const createdID = '99999999-aaaa-bbbb-cccc-000000000009';
const payload = '"><img src=x onerror="window.__pwned = true">';

// The standalone test server serves only the UI, so the connection-status
// poll of the agent API answers 404 there. That is a harness artefact, not a
// page error, and is the only message ignored.
function captureBrowserErrors(page: Page) {
  const errors: string[] = [];
  page.on('pageerror', error => errors.push(error.message));
  page.on('console', message => {
    if (message.type() !== 'error' && message.type() !== 'warning') return;
    if (message.location().url.endsWith('/v1/agent/self')) return;
    errors.push(message.text());
  });
  return errors;
}

// Chromium logs one console error for every document answered with an error
// status. The error-state tests request those statuses on purpose, so they
// expect exactly these messages and nothing else.
const statusText: Record<number, string> = {
  403: 'Forbidden',
  404: 'Not Found',
  503: 'Service Unavailable',
};
function statusError(status: number) {
  return `Failed to load resource: the server responded with a status of ${status} (${statusText[status]})`;
}

test.describe('dynamic host volumes', () => {
  test('lists dynamic host volumes with columns, claim counts and a node filter', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto('/ui/host-volumes?namespace=team');

    await expect(page).toHaveTitle(/Dynamic host volumes/);
    await expect(page.getByRole('heading', { level: 1, name: 'Dynamic host volumes' })).toBeVisible();
    await expect(page.getByText('CSI volumes are listed under CSI')).toBeVisible();
    for (const name of ['Name', 'State', 'Namespace', 'Node', 'Node pool', 'Plugin', 'Capacity', 'Claims']) {
      await expect(page.getByRole('columnheader', { name, exact: true })).toBeVisible();
    }

    const rows = page.locator('tr[data-volume-id]');
    await expect(rows).toHaveCount(2);
    // Two volumes share a name; each shows only its own claims.
    await expect(rows.nth(0).locator('[data-claims]')).toHaveAttribute('data-claims', '2');
    await expect(rows.nth(1).locator('[data-claims]')).toHaveAttribute('data-claims', '1');
    await expect(rows.nth(0)).toContainText('mkdir');
    await expect(rows.nth(1)).toContainText('None (registered)');
    await expect(rows.nth(0)).toContainText('1.0 GB');

    await page.getByLabel('Node', { exact: true }).selectOption(nodeB);
    await expect(rows).toHaveCount(1);
    await expect(rows.first()).toHaveAttribute('data-volume-id', volumeB);
    await expect(page).toHaveURL(new RegExp(`node=${nodeB}`));
    // The selector still offers every node of the unfiltered list.
    await expect(page.locator('#host-volume-node-filter option')).toHaveCount(3);

    expect(browserErrors).toEqual([]);
  });

  test('shows every section of a volume and renders operator values as text', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    page.on('dialog', dialog => {
      browserErrors.push(`unexpected dialog: ${dialog.message()}`);
      void dialog.dismiss();
    });
    await page.goto('/ui/host-volumes?namespace=team');
    await page.locator(`tr[data-volume-id="${volumeA}"]`).getByRole('link', { name: 'data-a' }).click();

    await expect(page).toHaveURL(new RegExp(`/ui/host-volumes/${volumeA}\\?namespace=team`));
    await expect(page.getByRole('heading', { level: 1, name: 'data-a' })).toBeVisible();
    for (const section of [
      'Identity', 'Status', 'Placement', 'Plugin', 'Capacity', 'Requested capabilities',
      'Constraints', 'Attachments', 'Claims', 'Lifecycle',
    ]) {
      await expect(page.getByRole('heading', { level: 2, name: section })).toBeVisible();
    }
    await expect(page.getByText('Diagnostics')).toBeVisible();
    await expect(page.getByText('Plugin reported a healthy mount')).toBeVisible();
    await expect(page.locator(`a[href^="/ui/allocations/${allocation}"]`).first()).toBeVisible();
    await expect(page.locator(`a[href^="/ui/clients/${nodeA}"]`).first()).toBeVisible();
    await expect(page.getByText('claim-1')).toBeVisible();
    await expect(page.getByText('claim-3')).toHaveCount(0);
    await expect(page.getByText(process.env.HOST_VOLUME_CREATED_TEXT!)).toBeVisible();

    // Host path and parameters appear literally; nothing was injected.
    await expect(page.getByText('/srv/<script>window.__pwned = true</script>')).toBeVisible();
    await expect(page.getByText('"><img src=x onerror="window.__pwned = true">')).toBeVisible();
    await expect(page.locator('main script, #main-content script, img[src="x"]')).toHaveCount(0);
    expect(await page.evaluate(() => (window as unknown as { __pwned?: boolean }).__pwned)).toBeUndefined();

    expect(browserErrors).toEqual([]);
  });

  test('shows the empty states', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto('/ui/host-volumes?namespace=empty-ns');
    await expect(page.getByRole('heading', { name: 'No dynamic host volumes', exact: true })).toBeVisible();

    await page.goto('/ui/host-volumes?namespace=team&node=cccccccc');
    await expect(page.getByRole('heading', { name: 'No dynamic host volumes match this node' })).toBeVisible();

    expect(browserErrors).toEqual([]);
  });

  test('shows a loading indicator while a filter request is pending', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto('/ui/host-volumes?namespace=slow');
    const indicator = page.locator('#host-volumes-loading');
    const opacity = () => indicator.evaluate(element => getComputedStyle(element).opacity);
    await expect.poll(opacity).toBe('0');

    await page.getByLabel('Node', { exact: true }).selectOption(nodeA);
    await expect.poll(opacity, { timeout: 1000 }).toBe('1');
    await expect(indicator).toContainText('Loading host volumes');
    await expect(page.locator('tr[data-volume-id]')).toHaveCount(1);
    await expect.poll(opacity).toBe('0');

    expect(browserErrors).toEqual([]);
  });

  test('distinguishes an unavailable backend from an empty list', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    const response = await page.goto('/ui/host-volumes?namespace=broken');
    expect(response?.status()).toBe(503);
    await expect(page.getByText('could not load dynamic host volumes')).toBeVisible();
    await expect(page.getByText('No dynamic host volumes')).toHaveCount(0);

    expect(browserErrors).toEqual([statusError(503)]);
  });

  test('shows a forbidden state', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    const response = await page.goto('/ui/host-volumes?namespace=denied');
    expect(response?.status()).toBe(403);
    await expect(page.getByText('Access Denied')).toBeVisible();
    await expect(page.getByText('host-volume-read').first()).toBeVisible();

    expect(browserErrors).toEqual([statusError(403)]);
  });

  test('shows not found, unavailable and forbidden states for a volume', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    const cases: Array<[string, number, string]> = [
      ['missing-volume', 404, 'dynamic host volume was not found'],
      ['broken-volume', 503, 'could not load the dynamic host volume'],
      ['denied-volume', 403, 'Access Denied'],
    ];
    for (const [id, status, text] of cases) {
      const response = await page.goto(`/ui/host-volumes/${id}?namespace=team`);
      expect(response?.status(), id).toBe(status);
      await expect(page.getByText(text).first(), id).toBeVisible();
    }
    const response = await page.goto(`/ui/host-volumes/${volumeA}?namespace=*`);
    expect(response?.status()).toBe(404);
    await expect(page.getByText('single namespace').first()).toBeVisible();

    expect(browserErrors).toEqual([404, 503, 403, 404].map(statusError));
  });

  test('is reachable from the sidebar', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto('/ui/jobs');
    const link = page.getByRole('link', { name: 'Host Volumes' });
    if (!(await link.isVisible())) await page.getByRole('button', { name: /System/ }).click();
    await link.click();
    await expect(page).toHaveURL(/\/ui\/host-volumes/);
    await expect(page.getByRole('heading', { level: 1, name: 'Dynamic host volumes' })).toBeVisible();

    expect(browserErrors).toEqual([]);
  });
});

// Writes reach the fake API, which records them; the specification reads them
// back to prove which call the page made, with which namespace and body.
interface Call { Method: string; Path: string; Query: string; Body: string }
const fakeAPI = process.env.HOST_VOLUME_FAKE_API ?? '';

async function recordedCalls(request: APIRequestContext): Promise<Call[]> {
  const response = await request.get(`${fakeAPI}/__calls`);
  return (await response.json()) as Call[];
}

async function callsTo(request: APIRequestContext, path: string): Promise<Call[]> {
  return (await recordedCalls(request)).filter(call => call.Path === path);
}

// Chromium logs one console error per answered 4xx status of a request. The
// write tests refuse requests on purpose, so only other messages count.
function unexpectedErrors(errors: string[]) {
  return errors.filter(message => !message.startsWith('Failed to load resource: the server responded with a status of'));
}

async function fillCreate(page: Page, fields: { name: string; plugin?: string; namespace?: string }) {
  await page.getByLabel('Name', { exact: false }).first().fill(fields.name);
  if (fields.namespace !== undefined) await page.locator('#hv-namespace').fill(fields.namespace);
  await page.locator('#hv-plugin_id').fill(fields.plugin ?? 'mkdir');
}

test.describe('dynamic host volume write workflows', () => {
  test('create validates, reviews and creates in the namespace chosen in the form', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    const callsBefore = (await recordedCalls(request)).length;
    // The page namespace is the wildcard: the form picks the namespace and the
    // write must still carry it.
    await page.goto('/ui/host-volumes?namespace=*');
    await page.locator('[data-hv-action="create"]').click();
    await expect(page.getByRole('heading', { level: 1, name: 'Create dynamic host volume' })).toBeVisible();
    await expect(page.locator('#hv-namespace')).toHaveValue('');

    await page.getByRole('button', { name: 'Review' }).click();
    const summary = page.locator('[data-hv-summary]');
    await expect(summary).toContainText('There is a problem with the volume');
    await expect(page.locator('#hv-error-name')).toHaveText('Name is required');
    await expect(page.locator('#hv-error-namespace')).toHaveText('Namespace is required');
    await expect(page.locator('#hv-error-plugin_id')).toHaveText('Plugin ID is required');
    await expect(page.locator('#hv-name')).toHaveAttribute('aria-describedby', 'hv-error-name');
    await expect(page.locator('#hv-name')).toHaveAttribute('aria-invalid', 'true');
    await expect(summary).toBeFocused();
    expect((await recordedCalls(request)).length).toBe(callsBefore);

    await fillCreate(page, { name: 'new-vol', namespace: '*' });
    // A minimum without a maximum is valid (#130); a minimum above the
    // maximum is not.
    await page.locator('#hv-capacity_min').fill('1 GiB');
    await page.locator('#hv-capacity_max').fill('512 MiB');
    await page.getByRole('button', { name: 'Review' }).click();
    await expect(page.locator('#hv-error-namespace')).toHaveText('Choose one namespace; the wildcard is not allowed');
    await expect(page.locator('#hv-error-capacity_max')).toHaveText('Minimum capacity must not exceed the maximum');

    await page.locator('#hv-namespace').fill('team');
    await page.locator('#hv-capacity_max').fill('2 GiB');
    await page.locator('#hv-param-key-0').fill('mode');
    await page.locator('#hv-param-value-0').fill('fast');
    await page.getByRole('button', { name: 'Review' }).click();
    const review = page.locator('[data-hv-form][data-hv-step="review"]');
    await expect(review.getByRole('heading', { name: 'Review' })).toBeVisible();
    await expect(review).toContainText('new-vol');
    await expect(review).toContainText('mode = fast');
    expect((await recordedCalls(request)).length).toBe(callsBefore);

    await page.getByRole('button', { name: 'Back to the form' }).click();
    await expect(page.locator('#hv-name')).toHaveValue('new-vol');
    await page.getByRole('button', { name: 'Review' }).click();
    await page.getByRole('button', { name: 'Confirm and create' }).click();

    await expect(page).toHaveURL(new RegExp(`/ui/host-volumes/${createdID}\\?namespace=team`));
    await expect(page.getByRole('heading', { level: 1, name: 'new-vol' })).toBeVisible();
    const calls = await callsTo(request, '/v1/volume/host/create');
    expect(calls).toHaveLength(1);
    expect(calls[0].Method).toBe('PUT');
    expect(new URLSearchParams(calls[0].Query).get('namespace')).toBe('team');
    const volume = JSON.parse(calls[0].Body).Volume;
    expect(volume).toMatchObject({
      Name: 'new-vol', Namespace: 'team', Type: 'host', PluginID: 'mkdir',
      RequestedCapacityMinBytes: 1 << 30, RequestedCapacityMaxBytes: 2 * 2 ** 30, Parameters: { mode: 'fast' },
    });
    expect(volume.ID).toBe('');
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('register says the existing path is only added and its contents are not touched', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    const callsBefore = (await recordedCalls(request)).length;
    await page.goto('/ui/host-volumes?namespace=team');
    await page.locator('[data-hv-action="register"]').click();
    await expect(page.getByRole('heading', { level: 1, name: 'Register dynamic host volume' })).toBeVisible();

    await page.locator('#hv-name').fill('reg-vol');
    await page.locator('#hv-node_id').fill(nodeA);
    await page.locator('#hv-host_path').fill('relative/dir');
    await page.getByRole('button', { name: 'Review' }).click();
    await expect(page.locator('#hv-error-host_path')).toHaveText('Host path must be an absolute path');

    await page.locator('#hv-host_path').fill('/srv/existing');
    await page.getByRole('button', { name: 'Review' }).click();
    await expect(page.locator('[data-hv-review-note]')).toHaveText(
      'The existing path will be added to Wander state. Its contents will not be copied or modified.');
    expect((await recordedCalls(request)).length).toBe(callsBefore);
    await page.getByRole('button', { name: 'Confirm and register' }).click();

    await expect(page).toHaveURL(new RegExp(`/ui/host-volumes/${createdID}\\?namespace=team`));
    const calls = await callsTo(request, '/v1/volume/host/register');
    expect(calls).toHaveLength(1);
    expect(JSON.parse(calls[0].Body).Volume).toMatchObject({
      Name: 'reg-vol', Namespace: 'team', Type: 'host', NodeID: nodeA, HostPath: '/srv/existing', PluginID: '',
    });
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('shows the cluster refusal, a plugin error and the forbidden state inside the form', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    const submit = async (name: string, namespace = 'team') => {
      await page.goto('/ui/host-volumes/create?namespace=team');
      await fillCreate(page, { name, namespace });
      await page.getByRole('button', { name: 'Review' }).click();
      await page.getByRole('button', { name: 'Confirm and create' }).click();
    };

    await submit('server-reject');
    await expect(page.locator('[data-hv-banner="error"]')).toContainText('invalid volume: PluginID: required');
    await expect(page.locator('#hv-name')).toHaveValue('server-reject');
    await expect(page).toHaveURL(/\/ui\/host-volumes\/create/);

    await submit('plugin-fail');
    const banner = page.locator('[data-hv-banner="error"]');
    await expect(banner).toContainText('The plugin or the cluster reported an error: plugin failed');
    // The server text is shown as text; nothing was injected.
    await expect(banner).toContainText('<img src=x onerror="window.__pwned = true">');
    await expect(page.locator('main img[src="x"]')).toHaveCount(0);
    expect(await page.evaluate(() => (window as unknown as { __pwned?: boolean }).__pwned)).toBeUndefined();

    await submit('any-name', 'denied');
    const forbidden = page.locator('[data-hv-banner="forbidden"]');
    await expect(forbidden).toContainText('Access denied');
    await expect(forbidden).toContainText('host-volume-create');
    await expect(page.getByText('could not be reached')).toHaveCount(0);
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('edit pre-fills every replaced field and sends the stored identity with the volume ID', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto(`/ui/host-volumes/${volumeA}?namespace=team`);
    await page.locator('[data-hv-action="edit"]').click();
    await expect(page.getByRole('heading', { level: 1, name: 'Edit dynamic host volume' })).toBeVisible();

    const fixed = page.locator('section[aria-labelledby="hv-fixed-heading"]');
    await expect(fixed).toContainText(volumeA);
    await expect(fixed).toContainText('mkdir');
    await expect(page.locator('#hv-name')).toHaveCount(0);
    await expect(page.locator('#hv-capacity_min')).toHaveValue('512 MiB');
    await expect(page.locator('#hv-capacity_max')).toHaveValue('2 GiB');
    await expect(page.locator('#hv-con-ltarget-0')).toHaveValue('${attr.kernel.name}');
    await expect(page.locator('#hv-param-key-0')).toHaveValue('mode');
    await expect(page.locator('#hv-param-value-0')).toHaveValue(payload);
    expect(await page.evaluate(() => (window as unknown as { __pwned?: boolean }).__pwned)).toBeUndefined();

    await page.locator('#hv-capacity_max').fill('4 GiB');
    await page.getByRole('button', { name: 'Review' }).click();
    await expect(page.locator('[data-hv-review-note]')).toContainText('replaces');
    await page.getByRole('button', { name: 'Confirm and save changes' }).click();

    await expect(page).toHaveURL(new RegExp(`/ui/host-volumes/${volumeA}\\?namespace=team`));
    const calls = await callsTo(request, '/v1/volume/host/create');
    const update = calls.map(call => JSON.parse(call.Body).Volume).find(volume => volume.ID === volumeA);
    expect(update).toMatchObject({
      ID: volumeA, Name: 'data-a', Namespace: 'team', PluginID: 'mkdir', NodeID: nodeA, RequestedCapacityMaxBytes: 4 * 2 ** 30,
      Parameters: { mode: payload },
    });
    expect(update.Constraints).toEqual([{ LTarget: '${attr.kernel.name}', Operand: '=', RTarget: 'linux' }]);
    expect(update.RequestedCapabilities).toHaveLength(1);
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('delete names the volume, needs confirmation and says the plugin deletes the data', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto(`/ui/host-volumes/${volumeA}?namespace=team`);
    await expect(page.locator('[data-hv-action="deregister"]')).toHaveCount(0);
    await page.locator('[data-hv-action="delete"]').click();

    const dialog = page.getByRole('dialog', { name: 'Delete dynamic host volume' });
    await expect(dialog).toBeVisible();
    await expect(dialog).toContainText('data-a');
    await expect(dialog).toContainText(volumeA);
    await expect(dialog).toContainText('team');
    await expect(dialog).toContainText(nodeA);
    await expect(dialog).toContainText('The plugin will delete the volume and its data.');
    await dialog.getByRole('button', { name: 'Cancel' }).click();
    await expect(dialog).toBeHidden();
    expect(await callsTo(request, `/v1/volume/host/${volumeA}/delete`)).toHaveLength(0);

    await page.locator('[data-hv-action="delete"]').click();
    await dialog.getByRole('button', { name: 'Delete volume' }).click();
    await expect(page).toHaveURL(/\/ui\/host-volumes\?namespace=team/);
    const calls = await callsTo(request, `/v1/volume/host/${volumeA}/delete`);
    expect(calls).toHaveLength(1);
    expect(calls[0].Method).toBe('DELETE');
    expect(new URLSearchParams(calls[0].Query).get('namespace')).toBe('team');
    expect(calls[0].Query).not.toContain('force');
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('deleting a registered volume deregisters it and says the directory is kept', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto(`/ui/host-volumes/${registered}?namespace=team`);
    await expect(page.locator('[data-hv-action="delete"]')).toHaveCount(0);
    await page.locator('[data-hv-action="deregister"]').click();

    const dialog = page.getByRole('dialog', { name: 'Deregister dynamic host volume' });
    await expect(dialog).toContainText('data-reg');
    await expect(dialog).toContainText('The directory on the node is kept');
    await expect(dialog).not.toContainText('The plugin will delete');
    await dialog.getByRole('button', { name: 'Deregister volume' }).click();
    await expect(page).toHaveURL(/\/ui\/host-volumes\?namespace=team/);
    expect(await callsTo(request, `/v1/volume/host/${registered}/deregister`)).toHaveLength(1);
    expect(await callsTo(request, `/v1/volume/host/${registered}/delete`)).toHaveLength(0);
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('claim delete names the claim and says the volume and its data are not affected', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto(`/ui/host-volumes/${volumeA}?namespace=team`);
    await page.locator('[data-hv-action="claim-delete"]').first().click();

    const dialog = page.getByRole('dialog', { name: 'Delete claim' });
    await expect(dialog).toContainText('claim-1');
    await expect(dialog).toContainText('web');
    await expect(dialog).toContainText('app');
    await expect(dialog).toContainText('The volume and its data are not affected.');
    await dialog.getByRole('button', { name: 'Delete claim' }).click();

    await expect(page).toHaveURL(new RegExp(`/ui/host-volumes/${volumeA}\\?namespace=team`));
    const calls = await callsTo(request, '/v1/volumes/claim/claim-1');
    expect(calls).toHaveLength(1);
    expect(calls[0].Method).toBe('DELETE');
    expect(new URLSearchParams(calls[0].Query).get('namespace')).toBe('team');
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('a refused delete shows the server message inside the dialog and offers no force', async ({ page }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto(`/ui/host-volumes/${inUse}?namespace=team`);
    await page.locator('[data-hv-action="delete"]').click();
    const dialog = page.getByRole('dialog', { name: 'Delete dynamic host volume' });
    await dialog.getByRole('button', { name: 'Delete volume' }).click();

    await expect(dialog.locator('[data-hv-banner="error"]')).toContainText('volume has live claims');
    await expect(dialog).toBeVisible();
    await expect(page).toHaveURL(new RegExp(`/ui/host-volumes/${inUse}`));
    await expect(page.getByText(/force/i)).toHaveCount(0);
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });

  test('refuses a cross-site post before calling the API', async ({ request }) => {
    const before = (await recordedCalls(request)).length;
    const response = await request.post(`/ui/host-volumes/${volumeA}/delete?namespace=team`, {
      headers: { Origin: 'https://evil.example' },
    });
    expect(response.status()).toBe(403);
    expect((await recordedCalls(request)).length).toBe(before);
  });
});

test.describe('read-only session', () => {
  test.use({ extraHTTPHeaders: { 'X-Nomad-Token': 'synthetic-reader' } });

  test('hides every write action and the server still refuses a direct post', async ({ page, request }) => {
    const browserErrors = captureBrowserErrors(page);
    await page.goto('/ui/host-volumes?namespace=team');
    await expect(page.getByRole('heading', { level: 1, name: 'Dynamic host volumes' })).toBeVisible();
    await expect(page.locator('[data-hv-action]')).toHaveCount(0);

    await page.goto(`/ui/host-volumes/${volumeA}?namespace=team`);
    await expect(page.getByRole('heading', { level: 1, name: 'data-a' })).toBeVisible();
    await expect(page.getByText('claim-1')).toBeVisible();
    await expect(page.locator('[data-hv-action]')).toHaveCount(0);

    const before = (await recordedCalls(request)).length;
    const response = await request.post(`/ui/host-volumes/${volumeA}/delete?namespace=team`, { headers: { 'HX-Request': 'true' } });
    expect(response.status()).toBe(403);
    expect(await response.text()).toContain('host-volume-delete');
    expect((await recordedCalls(request)).length).toBe(before);

    const form = await page.goto('/ui/host-volumes/create?namespace=team');
    expect(form?.status()).toBe(403);
    await expect(page.getByText('host-volume-create').first()).toBeVisible();
    expect(unexpectedErrors(browserErrors)).toEqual([]);
  });
});

test.describe('create-only session', () => {
  test.use({ extraHTTPHeaders: { 'X-Nomad-Token': 'synthetic-creator' } });

  test('offers create but not register, delete or claim delete', async ({ page }) => {
    await page.goto('/ui/host-volumes?namespace=team');
    await expect(page.locator('[data-hv-action="create"]')).toBeVisible();
    await expect(page.locator('[data-hv-action="register"]')).toHaveCount(0);

    await page.goto(`/ui/host-volumes/${volumeA}?namespace=team`);
    await expect(page.locator('[data-hv-action="edit"]')).toBeVisible();
    await expect(page.locator('[data-hv-action="delete"]')).toHaveCount(0);
    await expect(page.locator('[data-hv-action="claim-delete"]')).toHaveCount(0);
  });
});
