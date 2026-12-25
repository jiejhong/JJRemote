import {defineConfig} from '@playwright/test';
export default defineConfig({
 testDir:'./e2e',workers:1,timeout:50000,
 use:{viewport:{width:1440,height:960},channel:process.env.PLAYWRIGHT_CHANNEL||undefined,trace:'off',screenshot:'off'}
});
