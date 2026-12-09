import { type ChildProcess, execFileSync, spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { createServer } from "node:net";
import { closeSync, openSync } from "node:fs";
import { mkdtemp, readFile, rm, writeFile } from "node:fs/promises";
import { homedir, tmpdir } from "node:os";
import { basename, join } from "node:path";
import { expect, test } from "@playwright/test";

const token = "isolated-test-service-token-godesk";
const turnSecret = "isolated-test-relay-secret-godesk";
const webToken = "isolated-web-password";
const evidence = process.env.GODESK_WEB_EVIDENCE;
const hash = (value: Buffer) =>
	createHash("sha256").update(value).digest("hex");
const fixturePath = process.env.GODESK_WEB_FIXTURE;
const serverPath = process.env.GODESK_WEB_SERVER;

async function tcpPort() {
	const server = createServer();
	return await new Promise<number>((resolve, reject) => {
		server.once("error", reject);
		server.listen(0, "127.0.0.1", () => {
			const addr = server.address();
			server.close(() => {
				if (addr && typeof addr !== "string") resolve(addr.port);
				else reject(new Error("could not allocate test port"));
			});
		});
	});
}

function launch(
	file: string,
	args: string[],
	env: NodeJS.ProcessEnv,
	log: string,
) {
	const fd = openSync(log, "w", 0o600);
	try {
		return spawn(file, args, {
			stdio: ["ignore", fd, fd],
			env: { ...process.env, ...env },
		});
	} finally {
		closeSync(fd);
	}
}

async function close(child?: ChildProcess) {
	if (!child || child.exitCode !== null || child.signalCode !== null) return;
	await new Promise<void>((resolve) => {
		child.once("exit", () => resolve());
		child.kill("SIGTERM");
		const deadline = setTimeout(() => {
			child.kill("SIGKILL");
			resolve();
		}, 2500);
		deadline.unref();
	});
}

type Ready = { code: string; lan: string };
let server: ChildProcess;
let fixture: ChildProcess;
let dir: string;
let folder: string;
let remote: string;
let ready: Ready;

async function read(name: string) {
	return readFile(join(dir, name), "utf8").catch(() => "");
}

test.beforeAll(async ({ request }, info) => {
	if (!fixturePath || !serverPath)
		throw new Error(
			"Build godesk-server and go test -c ./internal/ui/app, then set GODESK_WEB_SERVER and GODESK_WEB_FIXTURE.",
		);
	dir = await mkdtemp(join(tmpdir(), "godesk-web-e2e-"));
	folder = await mkdtemp(join(homedir(), "godesk-web-transfer-"));
	const port = await tcpPort();
	const cert = join(dir, "cert.pem");
	const key = join(dir, "key.pem");
	execFileSync(
		"openssl",
		[
			"req",
			"-x509",
			"-newkey",
			"ec",
			"-pkeyopt",
			"ec_paramgen_curve:prime256v1",
			"-nodes",
			"-keyout",
			key,
			"-out",
			cert,
			"-days",
			"1",
			"-subj",
			"/CN=127.0.0.1",
			"-addext",
			"subjectAltName=IP:127.0.0.1",
		],
		{ stdio: "ignore" },
	);

	remote = `https://127.0.0.1:${port}`;
	const env = { GODESK_SERVER_TOKEN: token, GODESK_TURN_SECRET: turnSecret };
	server = launch(
		serverPath,
		[
			"-listen",
			`127.0.0.1:${port}`,
			"-tls-cert",
			cert,
			"-tls-key",
			key,
			"-web-token",
			webToken,
			"-turn-listen",
			"127.0.0.1:0",
			"-turn-tcp-listen",
			"127.0.0.1:0",
			"-turn-tls-listen",
			"127.0.0.1:0",
			"-turn-public-ip",
			"127.0.0.1",
			"-relay-bind",
			"127.0.0.1",
			"-relay-min",
			"45000",
			"-relay-max",
			"45063",
		],
		env,
		join(dir, "server.log"),
	);
	await expect
		.poll(async () =>
			(await request.get(`${remote}/healthz`).catch(() => null))?.status(),
		)
		.toBe(200);
	fixture = launch(
		fixturePath,
		["-test.run=^TestWebE2EHost$", "-test.v", "-test.timeout=4m"],
		{
			...env,
			GODESK_WEB_E2E_DIR: dir,
			GODESK_WEB_E2E_SERVER: remote,
			GODESK_WEB_E2E_CA: cert,
		},
		join(dir, "host.log"),
	);
	await expect.poll(() => read("ready.json")).not.toBe("");
	ready = JSON.parse(await read("ready.json"));
	if (evidence)
		await writeFile(
			join(evidence, "browser-startup.json"),
			JSON.stringify(
				{ code: ready.code, browser: info.project.use.channel },
				null,
				2,
			),
		);
});

test.afterAll(async ({ browserName }, info) => {
	await close(fixture);
	await close(server);
	if (dir) {
		for (const name of ["host.log", "server.log", "input.log"]) {
			const contents = await read(name);
			if (contents) {
				await info.attach(`${browserName}-${name}`, {
					body: contents,
					contentType: "text/plain",
				});
				if (evidence) await writeFile(join(evidence, name), contents);
			}
		}
		await rm(dir, { recursive: true, force: true });
	}
	if (folder) await rm(folder, { recursive: true, force: true });
});

for (const method of ["remote", "lan"] as const) {
	test(`${method} approval, video, input, clipboard and SHA-256 file roundtrip`, async ({
		page,
	}, info) => {
		const shot = (name: string) =>
			page.screenshot({
				path: evidence
					? join(evidence, `${method}-${name}.png`)
					: info.outputPath(`${method}-${name}.png`),
			});
		const browserErrors: string[] = [];
		page.on("pageerror", (error) => browserErrors.push(error.message));
		// The automated download covers the portable path. The native file picker
		// requires interaction with a system dialog.
		await page.addInitScript(() => {
			Object.defineProperty(window, "showSaveFilePicker", {
				configurable: true,
				value: undefined,
			});
		});
		await rm(join(dir, "pending"), { force: true });
		let offersMDNS = false;
		page.on("websocket", (socket) => {
			socket.on("framesent", ({ payload }) => {
				if (
					typeof payload === "string" &&
					/candidate:[^\\]+\.local /.test(payload)
				)
					offersMDNS = true;
			});
		});
		await page.goto(method === "remote" ? remote : ready.lan);
		await expect(page.locator("#connect-submit")).toBeEnabled();
		await shot("connect");
		if (method === "remote") {
			await page.getByLabel("对方设备码").fill(ready.code);
			await page.getByLabel("网页访问口令").fill(webToken);
		}
		await page.getByLabel("密码", { exact: true }).fill("123456");
		await page.getByRole("button", { name: "连接", exact: true }).click();
		if (method === "lan") {
			await expect(page.locator("#confirm-code")).toHaveText(ready.code);
			await shot("tofu");
			await page.getByRole("button", { name: "设备码一致" }).click();
		}
		const waiting = page.getByRole("heading", { name: "等待对方允许" });
		await expect(waiting.or(page.getByRole("alert"))).toBeVisible({
			timeout: 35_000,
		});
		const alert = page.getByRole("alert");
		if (await alert.isVisible())
			throw new Error((await alert.textContent()) ?? "connection failed");
		await expect
			.poll(() => read("pending"))
			.toMatch(/^网页版 · (Chrome|Edge) · (macOS|Linux)$/);
		await expect(page.locator("#session")).toBeHidden();
		await shot("approval");
		await writeFile(join(dir, "decision"), "accept");
		await expect(page.locator("#session")).toBeVisible();
		await expect
			.poll(() =>
				page
					.locator("video")
					.evaluate((video) => (video as HTMLVideoElement).videoWidth),
			)
			.toBe(640);
		await page.mouse.move(380, 12);
		await expect(page.locator("#values")).toContainText(/直连|中继/);
		await shot("session");
		const connection = {
			offersMDNS,
			secureContext: await page.evaluate(() => window.isSecureContext),
			stats: await page.locator("#values").textContent(),
		};
		if (evidence)
			await writeFile(
				join(evidence, `${method}-ice.json`),
				JSON.stringify(connection, null, 2),
			);
		const previous = (await read("input.log")).trim().split("\n").length;
		await page.locator("#stage").click();
		await page.keyboard.press("a");
		await expect
			.poll(async () => {
				const lines = (await read("input.log")).trim().split("\n");
				return lines.slice(Math.max(0, previous - 1)).join("\n");
			})
			.toMatch(/"HID":4,"DX":0/);
		await expect.poll(() => read("input.log")).toMatch(/"Kind":2.*"Down":true/);
		const movesBefore =
			(await read("input.log")).match(/"Kind":1,/g)?.length ?? 0;
		await page.locator("#stage").evaluate(async (stage) => {
			const box = stage.getBoundingClientRect();
			for (let i = 0; i < 32; i++) {
				stage.dispatchEvent(
					new PointerEvent("pointermove", {
						pointerType: "mouse",
						clientX: box.left + box.width / 2 + i - 31,
						clientY: box.top + box.height / 2,
					}),
				);
			}
			await new Promise(requestAnimationFrame);
		});
		await expect
			.poll(async () => {
				const text = await read("input.log");
				const moves = (text.match(/"Kind":1,/g)?.length ?? 0) - movesBefore;
				const last = text
					.trim()
					.split("\n")
					.filter((line) => line.includes('"Kind":1,'))
					.at(-1);
				return { moves, lastX: last ? JSON.parse(last).X : null };
			})
			.toEqual({ moves: 1, lastX: 0.5 });
		await page.mouse.move(380, 12);
		await page.locator("#open-clipboard").click();
		await expect(page.locator("#remote-clipboard")).toHaveValue(
			"来自被控端 · GoDesk",
		);
		await page.locator("#send-clipboard").fill(`浏览器 → 被控端 · ${method}`);
		await page.locator("#paste-remote").click();
		await expect(page.locator("#clipboard-status")).toHaveText("已发到对方");
		await expect
			.poll(() => read("clipboard-received.txt"))
			.toBe(`浏览器 → 被控端 · ${method}`);
		await page.locator("#tab-files").click();
		await page
			.getByRole("button", { name: new RegExp(basename(folder)) })
			.click();
		const content = Buffer.alloc(180_001, method === "remote" ? 0x5a : 0xa5);
		const filename = `${method}-roundtrip.bin`;
		await page.locator("#upload").setInputFiles({
			name: filename,
			mimeType: "application/octet-stream",
			buffer: content,
		});
		await expect(page.locator("#transfer-status")).toContainText("已上传");
		expect(hash(await readFile(join(folder, filename)))).toBe(hash(content));
		const download = page.waitForEvent("download");
		await page.getByRole("button", { name: new RegExp(filename) }).click();
		const downloaded = await download;
		const path = await downloaded.path();
		expect(hash(await readFile(path))).toBe(hash(content));
		await expect(page.locator("#transfer-status")).toContainText(
			"SHA-256 校验通过",
		);
		await shot("files");
		if (method === "lan") {
			await page.locator("#upload").setInputFiles({
				name: "empty.bin",
				mimeType: "application/octet-stream",
				buffer: Buffer.alloc(0),
			});
			await expect(page.locator("#transfer-status")).toContainText(
				"已上传 empty.bin",
			);
			const emptyDownload = page.waitForEvent("download");
			await page.getByRole("button", { name: /empty\.bin/ }).click();
			expect(hash(await readFile(await (await emptyDownload).path()))).toBe(
				hash(Buffer.alloc(0)),
			);
		}
		await page.locator("#close-panel").click();
		await page.setViewportSize({ width: 390, height: 844 });
		await expect(
			page.getByRole("navigation", { name: "触控工具栏" }),
		).toBeVisible();
		await shot("touch");
		await page.setViewportSize({ width: 1280, height: 760 });
		await page.mouse.move(380, 12);
		await page.locator("#disconnect").click();
		await expect(page.locator("#connect-page")).toBeVisible();
		expect(browserErrors).toEqual([]);
	});
}

test("a wrong password and a local rejection keep the session closed", async ({
	page,
}) => {
	await page.goto(remote);
	await expect(page.locator("#connect-submit")).toBeEnabled();
	await page.getByLabel("对方设备码").fill(ready.code);
	await page.getByLabel("网页访问口令").fill(webToken);
	await page.getByText("传文件", { exact: true }).click();
	await page.getByLabel("密码", { exact: true }).fill("wrong");
	await page.locator("#connect-submit").click();
	await expect(page.getByRole("alert")).toHaveText("密码错误");
	await expect(page.locator("#session")).toBeHidden();
	await page.getByLabel("密码", { exact: true }).fill("123456");
	await page.locator("#connect-submit").click();
	await expect(
		page.getByRole("heading", { name: "等待对方允许" }),
	).toBeVisible();
	await writeFile(join(dir, "decision"), "reject");
	await expect(page.getByRole("alert")).toHaveText("对方拒绝了连接请求");
	await expect(page.locator("#session")).toBeHidden();
});

test("losing LAN signaling dismisses the first identity prompt", async ({
	page,
}) => {
	await page.routeWebSocket("**/v1/lan", (socket) => {
		const upstream = socket.connectToServer();
		upstream.onMessage((message) => {
			socket.send(message);
			setTimeout(() => socket.close(), 350);
		});
	});
	await page.goto(ready.lan);
	await page.locator("#password").fill("123456");
	await page.locator("#connect-submit").click();
	await expect(
		page.getByRole("heading", { name: "核对对方设备码" }),
	).toBeVisible();
	await expect(page.getByRole("alert")).toContainText("信令连接已关闭");
	await expect(page.locator("#connecting")).toBeHidden();
});

test("clearing browser records removes the saved access password in every tab", async ({
	context,
	page,
}) => {
	await page.goto(remote);
	await expect(page.locator("#connect-submit")).toBeEnabled();
	const previousID = await page.locator("#identity-code").textContent();
	await page.getByLabel("对方设备码").fill(ready.code);
	await page.getByLabel("网页访问口令").fill(webToken);
	await page.getByText("传文件", { exact: true }).click();
	await page.getByLabel("密码", { exact: true }).fill("123456");
	await page.locator("#connect-submit").click();
	await expect(
		page.getByRole("heading", { name: "等待对方允许" }),
	).toBeVisible();
	await writeFile(join(dir, "decision"), "accept");
	await expect(page.locator("#session")).toBeVisible();
	await expect(page.locator("#file-path")).not.toHaveText("");
	await page.locator("#disconnect").click();
	await expect(page.locator("#recent")).toContainText(ready.code);
	const other = await context.newPage();
	await other.goto(remote);
	await expect(other.getByLabel("网页访问口令")).toHaveValue(webToken);
	await expect(other.locator("#identity-code")).toHaveText(previousID ?? "");
	page.once("dialog", (dialog) => {
		void dialog.accept();
	});
	await page.getByRole("button", { name: "清除", exact: true }).click();
	await expect(other.getByLabel("网页访问口令")).toHaveValue("");
	await expect(other.locator("#identity-code")).not.toHaveText(
		previousID ?? "",
	);
	await other.reload();
	await expect(other.locator("#connect-submit")).toBeEnabled();
	await expect(other.getByLabel("网页访问口令")).toHaveValue("");
});
