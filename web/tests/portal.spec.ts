// What a person does with the portal, in a real browser on a real cluster.
import { readFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { expect, test, type Page } from '@playwright/test';

const axe = readFileSync(createRequire(import.meta.url).resolve('axe-core/axe.min.js'), 'utf8');

/** Everything the browser complained about. It has to stay empty. */
let complaints: string[] = [];

test.beforeEach(({ page }) => {
  complaints = [];
  page.on('console', (m) => { if (['error', 'warning'].includes(m.type())) complaints.push(m.text()); });
  page.on('pageerror', (e) => complaints.push(e.message));
});
test.afterEach(() => { expect(complaints).toEqual([]); });

async function signIn(page: Page, name: string) {
  await page.goto('/');
  await page.getByLabel('Your name').fill(name);
  await page.getByRole('button', { name: 'Sign in' }).click();
  await expect(page.getByRole('heading', { name: 'What do you want to run?' })).toBeVisible();
}

/** Contrast, labels and roles, and that nothing sticks out at the side. */
async function healthy(page: Page) {
  await page.evaluate(axe);
  const found = await page.evaluate(async () => {
    const { axe } = window as unknown as { axe: { run: () => Promise<{ violations: { id: string; nodes: { html: string }[] }[] }> } };
    return (await axe.run()).violations.map((v) => `${v.id}: ${v.nodes.map((n) => n.html.slice(0, 120)).join(' | ')}`);
  });
  expect(found).toEqual([]);
  const over = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
  expect(over, 'the page must not scroll sideways').toBeLessThanOrEqual(0);
}

test('a person provisions, watches, extends, customizes and deletes', async ({ page }, info) => {
  const user = `pw-${info.project.name}`;
  const name = `${user}-${Date.now().toString(36).slice(-5)}`;
  await signIn(page, user);
  await healthy(page);

  await test.step('find a template', async () => {
    await page.getByLabel('Search').fill('static');
    await expect(page.locator('.card')).toHaveCount(1);
    await page.getByLabel('Search').fill('');
    await page.getByRole('button', { name: 'database' }).click();
    await expect(page.locator('.card')).toHaveCount(1);
    await page.getByRole('button', { name: 'database' }).click();
    await page.getByRole('link', { name: 'Beacon' }).click();
    await expect(page.getByRole('heading', { name: 'What Runway will create' })).toBeVisible();
    await expect(page.locator('.creates')).toContainText('NetworkPolicy');
    await healthy(page);
  });

  await test.step('fill in the form', async () => {
    await page.getByRole('link', { name: 'Provision' }).click();
    await page.getByLabel('Name', { exact: true }).fill('Not A Name');
    await expect(page.locator('#name-wrong')).toBeVisible();
    await expect(page.getByRole('button', { name: 'Create it' })).toBeDisabled();
    await page.getByLabel('Name', { exact: true }).fill(name);
    await page.getByLabel('How long').fill('1');
    await page.getByLabel(/^Public URL/).check();
    await expect(page.getByText('The cluster accepts this.')).toBeVisible();
    await expect(page.locator('.creates')).toContainText('HTTPRoute');
    await healthy(page);
    await page.getByRole('button', { name: 'Create it' }).click();
  });

  await test.step('watch it being built, without reloading', async () => {
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible();
    const log = page.getByRole('region', { name: 'Log entries' });
    await expect(log).toContainText(`asked for "${name}" from template beacon`);
    await expect(log).toContainText('Created Deployment "web"');
    await expect(log).toContainText('Everything is up after', { timeout: 120_000 });
    await expect(page.getByRole('link', { name: `http://${name}.runway.localhost` })).toBeVisible();
    await log.getByText('Created Deployment "web"').click();
    await expect(log.getByText('Configuration').filter({ visible: true })).toBeVisible();
    await page.getByRole('button', { name: /^Show logs of web-/ }).first().click();
    await expect(page.getByText('Live', { exact: true })).toHaveCount(2);
    await healthy(page);
    await page.screenshot({ path: `test-results/environment-${info.project.name}.png`, fullPage: true });
  });

  await test.step('extend it', async () => {
    await page.getByLabel('Extend by').selectOption('30m');
    await page.getByRole('button', { name: 'Extend' }).click();
    await expect(page.getByText(/extended the lifetime from 1h to 1h30m/)).toBeVisible();
  });

  await test.step('customize it', async () => {
    await page.getByRole('button', { name: 'Customize' }).click();
    await page.getByLabel('Replicas').fill('99');
    await expect(page.locator('#replicas-web-wrong')).toBeVisible();
    await page.getByLabel('Replicas').fill('2');
    await expect(page.getByText('The cluster accepts this.')).toBeVisible();
    await page.getByRole('button', { name: 'Apply the changes' }).click();
    await expect(page.getByText(/changed web replicas from 1 to 2/)).toBeVisible();
  });

  await test.step('delete it, and find it in the archive', async () => {
    await page.getByRole('button', { name: 'Delete' }).click();
    await page.getByRole('button', { name: 'Yes, delete' }).click();
    await expect(page.getByText('it is in the archive').or(page.getByText('If it has ended'))).toBeVisible({ timeout: 120_000 });
    // The page asked for an environment that is gone. That 404 is the answer.
    complaints = complaints.filter((c) => !c.includes('404'));
    await page.getByRole('link', { name: 'archive', exact: true }).click();
    await page.getByRole('link', { name, exact: true }).click();
    await expect(page.getByText('Everything is gone')).toBeVisible();
    await page.getByRole('button', { name: 'Show the logs' }).click();
    await expect(page.getByRole('heading', { name: 'web', exact: true })).toBeVisible();
    await healthy(page);
  });

  await test.step('see it among everything else', async () => {
    await page.getByRole('navigation').getByRole('link', { name: 'Activity' }).click();
    await page.getByLabel('Environment', { exact: true }).fill(name);
    await page.getByLabel('Action').selectOption('Closed');
    await expect(page.locator('.log > li')).toHaveCount(1);
    const [file] = await Promise.all([page.waitForEvent('download'), page.getByRole('link', { name: 'Export CSV' }).click()]);
    expect(file.suggestedFilename()).toBe('runway-activity.csv');
    await healthy(page);
  });
});

test('an admin switches the cloud off, and templates that need it say so', async ({ page }) => {
  await signIn(page, 'admin');
  await page.getByRole('link', { name: /Connections/ }).click();
  await expect(page.getByRole('heading', { name: 'MockCloud' })).toBeVisible();
  await healthy(page);
  try {
    await page.getByRole('button', { name: 'Switch the cloud off' }).click();
    await expect(page.getByText('Now: Nowhere')).toBeVisible();
    await page.getByRole('navigation').getByRole('link', { name: 'Catalog' }).click();
    const cargo = page.locator('.card', { hasText: 'Cargo' });
    await expect(cargo).toContainText('An admin has switched the cloud off');
    await cargo.getByRole('link').click();
    await expect(page.getByRole('button', { name: 'Provision' })).toBeDisabled();
  } finally {
    await page.goto('/connections');
    await page.getByRole('button', { name: 'Use MockCloud' }).click();
    await expect(page.getByText('Now: MockCloud')).toBeVisible();
  }
});

test('works with the keyboard alone, and lets only admins choose the cloud', async ({ page }) => {
  await page.goto('/');
  await expect(page.getByLabel('Your name')).toBeFocused();
  await page.keyboard.type('pw-keys');
  await page.keyboard.press('Enter');
  await expect(page.getByRole('heading', { name: 'What do you want to run?' })).toBeFocused();
  await page.keyboard.press('Tab');
  await expect(page.getByLabel('Search')).toBeFocused();
  await page.goto('/connections');
  await expect(page.getByText('Only an admin can change this.')).toBeVisible();
});
