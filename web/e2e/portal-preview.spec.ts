import { test, expect } from '@playwright/test';
import { pathToFileURL } from 'node:url';
import { resolve } from 'node:path';

test('synthetic portal directory stays local, filters and fits a phone', async ({ page }) => {
  const urls: string[] = [];
  page.on('request', request => urls.push(request.url()));
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto(pathToFileURL(resolve('portal-preview/index.html')).href);
  await expect(page.getByText('模拟数据 · 只读预览')).toBeVisible();
  await expect(page.locator('.card')).toHaveCount(5);
  await expect(page.locator('.card button:disabled')).toHaveCount(5);
  expect(await page.locator('a, iframe').count()).toBe(0);
  for (const name of ['暗灰', '浅红', '浅白']) {
    await page.getByRole('button', { name, exact: true }).click();
    await expect(page.getByRole('button', { name, exact: true })).toHaveAttribute('aria-pressed', 'true');
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
  }
  await page.getByLabel('在线状态').selectOption('offline');
  await expect(page.locator('.card')).toHaveCount(1);
  await expect(page.locator('.card button')).toBeDisabled();
  await page.getByLabel('在线状态').selectOption('all');
  await page.getByLabel('搜索主机').fill('Claude Code');
  await expect(page.locator('.card')).toHaveCount(2);
  await page.getByLabel('搜索主机').fill('does-not-exist');
  await expect(page.locator('.card')).toHaveCount(0);
  await expect(page.getByText('没有匹配的模拟主机。')).toBeVisible();
  expect(urls.every(url => url.startsWith('file:'))).toBe(true);
});


test('Go-generated snapshots drive expiry and recovery without joining hosts', async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  const urls: string[] = [];
  page.on('request', request => urls.push(request.url()));
  await page.goto(pathToFileURL(resolve('portal-preview/index.html')).href);
  const a = page.locator('[data-fixture-id="fixture-a"]');
  const d = page.locator('[data-fixture-id="fixture-d"]');
  await expect(page.getByRole('heading', { name: '开发工作站 A', exact: true })).toHaveCount(2);
  const unchanged = await d.innerText();
  await expect(a).toHaveAttribute('data-revision', '7');
  await expect(a).toHaveAttribute('data-state', 'online');
  await expect(page.locator('.stat[data-state="online"] strong')).toHaveText('2');
  await expect(page.locator('#scenario-note')).toContainText('旧版本已拒绝');
  await page.getByLabel('搜索主机').fill('开发工作站 A');
  await expect(page.locator('.card')).toHaveCount(2);
  for (const state of ['offline', 'expired', 'online']) {
    await page.getByRole('button', { name: '推进模拟状态' }).click();
    await expect(a).toHaveAttribute('data-state', state);
    await expect(d).toHaveAttribute('data-state', 'unknown');
    expect(await d.innerText()).toBe(unchanged);
    await expect(a.locator('button')).toBeDisabled();
    await expect(d.locator('button')).toBeDisabled();
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
    await expect(page.locator('.stat[data-state="online"] strong')).toHaveText(state === 'online' ? '2' : '1');
  }
  await expect(a).toHaveAttribute('data-revision', '8');
  await expect(page.getByRole('button', { name: '推进模拟状态' })).toBeDisabled();
  await page.getByLabel('在线状态').selectOption('offline');
  await expect(page.locator('.card')).toHaveCount(0);
  await expect(page.getByText('没有匹配的模拟主机。')).toBeVisible();
  await page.getByLabel('在线状态').selectOption('all');
  await page.getByRole('button', { name: '重置' }).click();
  await expect(a).toHaveAttribute('data-revision', '7');
  expect(await page.locator('a, iframe').count()).toBe(0);
  expect(urls.every(url => url.startsWith('file:'))).toBe(true);
});
