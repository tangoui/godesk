import { defineConfig } from "@playwright/test";

export default defineConfig({
	testDir: "./e2e",
	timeout: 90_000,
	workers: 1,
	use: {
		channel: "chromium",
		launchOptions: { executablePath: process.env.GODESK_WEB_CHROMIUM },
		ignoreHTTPSErrors: true,
		acceptDownloads: true,
		viewport: { width: 1280, height: 760 },
		trace: "retain-on-failure",
	},
});
