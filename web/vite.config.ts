import { brotliCompressSync } from "node:zlib";
import { gzipSync } from "fflate";
import { defineConfig } from "vitest/config";

export default defineConfig({
	build: { target: ["chrome110", "firefox115", "safari16.4"] },
	plugins: [
		{
			name: "kkdesk-precompressed-assets",
			apply: "build",
			generateBundle: {
				order: "post",
				handler(_, bundle) {
					for (const [fileName, entry] of Object.entries(bundle)) {
						if (!/\.(css|html|js)$/.test(fileName)) continue;
						const source = Buffer.from(
							entry.type === "chunk" ? entry.code : entry.source,
						);
						for (const [suffix, compress] of [
							["br", brotliCompressSync],
							["gz", (data: Buffer) => gzipSync(data, { mtime: 0 })],
						] as const) {
							this.emitFile({
								type: "asset",
								fileName: `${fileName}.${suffix}`,
								source: compress(source),
							});
						}
					}
				},
			},
		},
	],
	test: { include: ["src/**/*.test.ts"] },
});
