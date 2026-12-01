import { defineConfig } from "vitest/config";

export default defineConfig({
	build: { target: ["chrome110", "firefox115", "safari16.4"] },
	test: { include: ["src/**/*.test.ts"] },
});
