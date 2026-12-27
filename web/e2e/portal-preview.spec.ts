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

