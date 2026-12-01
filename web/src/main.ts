import { Controls } from "./controls";
import { FilePanel } from "./file-panel";
import { normalizeCode, validCode } from "./protocol/auth";
import { Files } from "./protocol/files";
import { Session } from "./protocol/peer";
import { browserInfo } from "./protocol/signaling";
import { BrowserStore } from "./storage";
import "./style.css";

import { element as $ } from "./dom";
const form = $<HTMLFormElement>("#connect-form");
const codeInput = $<HTMLInputElement>("#device-code");
const password = $<HTMLInputElement>("#password");
const webToken = $<HTMLInputElement>("#web-token");
const connect = $<HTMLButtonElement>("#connect-submit");
const errorBox = $("#connect-error");
const dialog = $<HTMLDialogElement>("#connecting");
const verifyButton = $<HTMLButtonElement>("#confirm-identity");
const screen = $<HTMLVideoElement>("#screen");
const stage = $("#stage");
const surfaceStatus = $("#surface-status");
const activity = $("#session");
const toolbarArea = $("#toolbar-area");
const panel = $("#panel");
const clip = $<HTMLTextAreaElement>("#remote-clipboard");
const clipInput = $<HTMLTextAreaElement>("#send-clipboard");
const copy = $<HTMLButtonElement>("#copy-local");
const paste = $<HTMLButtonElement>("#paste-remote");
const keyboard = $<HTMLInputElement>("#mobile-keyboard");
const keyboardLock = $<HTMLButtonElement>("#keyboard-lock");

let config = { lan: false, webToken: false };
let store: BrowserStore;
const browserRecords =
	typeof BroadcastChannel === "undefined"
		? undefined
		: new BroadcastChannel("kkdesk-web-records");
let attempt: AbortController | undefined;
let stopActivity: ((reason?: string) => void) | undefined;
const label = (reason: unknown) =>
	reason instanceof Error ? reason.message : "网络不通，请检查连接后重试";

function clearForm() {
	webToken.value = "";
	codeInput.value = "";
	password.value = "";
	renderIdentity();
}

browserRecords?.addEventListener("message", () => {
	if (!store) return;
	attempt?.abort("cancel");
	if (stopActivity) stopActivity("浏览器记录已清除");
	void store
		.refresh()
		.then(clearForm)
		.catch((error) => showError(label(error)));
});

function showError(message = "") {
	errorBox.textContent = message;
	errorBox.hidden = !message;
}

function renderIdentity() {
	$("#identity-code").textContent = store.code;
	const recent = $("#recent");
	if (!store.recent.length) {
		const empty = document.createElement("small");
		empty.textContent = "还没有连接记录";
		recent.replaceChildren(empty);
		return;
	}
	recent.replaceChildren(
		...store.recent.map((entry) => {
			const button = document.createElement("button");
			const code = document.createElement("span");
			const time = document.createElement("small");
			button.type = "button";
			button.className = "recent";
			button.disabled = config.lan;
			code.className = "mono";
			code.textContent = entry.code;
			time.textContent = new Intl.DateTimeFormat("zh-CN", {
				month: "numeric",
				day: "numeric",
				hour: "2-digit",
				minute: "2-digit",
			}).format(entry.time);
			button.append(code, time);
			button.onclick = () => {
				codeInput.value = entry.code;
				password.focus();
			};
			return button;
		}),
	);
}

async function initialize() {
	try {
		const result = await fetch("/app-config.json", { cache: "no-store" });
		if (!result.ok) throw new Error("无法读取网页版服务配置");
		config = await result.json();
		store = await BrowserStore.open();
		$("#origin-status").textContent = config.lan
			? "局域网入口"
			: "已连接服务端";
		$("#origin-status").classList.add("success");
		$("#token-field").hidden = !config.webToken;
		webToken.required = config.webToken;
		webToken.value = config.webToken ? store.webToken : "";
		if (config.lan) {
			$("#connect-title").textContent = "连接这台电脑";
			$("#code-field").hidden = true;
			$("#lan-hint").hidden = false;
			codeInput.required = false;
		}
		renderIdentity();
		connect.disabled = false;
	} catch (error) {
		showError(label(error));
	}
}

function updateDialog(
	title: string,
	code: string,
	badges: string[],
	hint: string,
) {
	$("#connection-stage").textContent = title;
	$("#confirm-code").textContent = code;
	$("#confirm-code").hidden = !code;
	$("#stage-hint").textContent = hint;
	$("#steps").replaceChildren(
		...badges.map((message, index) => {
			const tag = document.createElement("span");
			tag.className = `tag${index < badges.length - 1 ? " success" : ""}`;
			tag.textContent = message;
			return tag;
		}),
	);
}

function checkLAN(signal: AbortSignal, code: string) {
	updateDialog(
		"核对对方设备码",
		code,
		[],
		"请在被控电脑 kkdesk 的「连接」页核对本机设备码。只有两边一致时才继续。",
	);
	verifyButton.hidden = false;
	return new Promise<void>((resolve, reject) => {
		const cancel = () => {
			verifyButton.onclick = null;
			verifyButton.hidden = true;
			reject(signal.reason);
		};
		if (signal.aborted) return cancel();
		signal.addEventListener("abort", cancel, { once: true });
		verifyButton.onclick = () => {
			signal.removeEventListener("abort", cancel);
			verifyButton.onclick = null;
			verifyButton.hidden = true;
			updateDialog(
				"正在校验对方身份",
				code,
				["身份核对中"],
				"正在验证被控电脑签名。",
			);
			resolve();
		};
	});
}

async function connectSession(event: SubmitEvent) {
	event.preventDefault();
	if (!store || attempt) return;
	const mode = new FormData(form).get("mode");
	const code = normalizeCode(codeInput.value);
	let secret = password.value.trim();
	const access = config.webToken ? webToken.value : "";
	const generation = store.generation;
	if (!config.lan && !validCode(code)) {
		showError("设备码格式不正确，请输入 KD- 开头的 12 位设备码");
		return;
	}
	if (!secret) {
		showError("请输入被控电脑的密码");
		return;
	}
	showError();
	const current = new AbortController();
	attempt = current;
	connect.disabled = true;
	password.value = "";
	verifyButton.hidden = true;
	let shownCode = code;
	let pendingClipboard = "";
	let cursor = 0;
	let locked = 0;
	let accessibility = true;
	let peer: Session | undefined;
	updateDialog(
		"正在连接",
		shownCode,
		["正在核对身份"],
		"正在建立信令与加密连接。",
	);
	dialog.showModal();
	try {
		await store.refresh();
		if (store.generation !== generation) {
			clearForm();
			throw new Error("浏览器记录已清除，请重新连接");
		}
		const options = {
			lan: config.lan,
			code,
			password: secret,
			webToken: access,
			mode: mode === "files" ? ("files" as const) : ("desktop" as const),
			seed: store.seed,
			signal: current.signal,
			checkLAN: async (key: string, code: string, signal: AbortSignal) => {
				shownCode = code;
				if (!(await store.check(location.host, key, generation)))
					await checkLAN(signal, code);
			},
			rememberLAN: (key: string) =>
				store.remember(location.host, key, generation),
		};
		secret = "";
		peer = await Session.connect(options, {
			status: (status) => {
				if (status === "password")
					updateDialog(
						"正在验证密码",
						shownCode,
						["✓ 身份已核对", "验证密码"],
						"密码证明通过加密数据通道发送。",
					);
				if (status === "approval") {
					const { browser, os } = browserInfo();
					updateDialog(
						"等待对方允许",
						shownCode,
						["✓ 身份已核对", "✓ 密码正确", "对方电脑确认中…"],
						`对方电脑将显示「网页版 · ${browser} · ${os}」的连接请求。`,
					);
				}
			},
			stream: (stream) => {
				screen.srcObject = stream;
				void screen.play().catch(() => {});
			},
			clipboard: (text) => {
				pendingClipboard = text;
				clip.value = text;
				copy.disabled = !text;
			},
			cursor: (shape) => {
				cursor = shape;
				updateCursor(shape);
			},
			lock: (state) => {
				locked = state;
				updateSurface(state, accessibility);
			},
			accessibility: (allowed) => {
				accessibility = allowed;
				updateSurface(locked, allowed);
			},
			closed: (reason) => {
				stopActivity?.(reason);
				current.abort(new Error(reason));
			},
		});
		options.password = "";
		current.signal.throwIfAborted();
		dialog.close();
		startActivity(
			peer,
			mode === "control",
			mode === "files",
			pendingClipboard,
			cursor,
			locked,
			accessibility,
		);
		void store
			.connected(peer.code, access, generation)
			.then(renderIdentity)
			.catch(() => {});
	} catch (error) {
		peer?.close();
		screen.srcObject = null;
		if (!(current.signal.aborted && current.signal.reason === "cancel"))
			showError(label(error));
	} finally {
		dialog.close();
		attempt = undefined;
		connect.disabled = false;
	}
}

const cursorNames = [
	"default",
	"pointer",
	"text",
	"not-allowed",
	"ew-resize",
	"ns-resize",
	"move",
	"grab",
	"grabbing",
];
function updateCursor(shape: number) {
	stage.style.cursor = cursorNames[shape] ?? "default";
}
function updateSurface(state: number, controlAllowed: boolean) {
	surfaceStatus.textContent =
		state > 1
			? "对方电脑已锁屏"
			: controlAllowed
				? ""
				: "对方电脑尚未允许键盘和鼠标控制";
}

type Lock = { lock: () => Promise<void>; unlock: () => void };
function startActivity(
	session: Session,
	control: boolean,
	filesOnly: boolean,
	clipboard: string,
	cursor: number,
	locked: number,
	accessibility: boolean,
) {
	const life = new AbortController();
	const { signal } = life;
	const on = (selector: string, action: (event: MouseEvent) => void) =>
		$(selector).addEventListener("click", action, { signal });
	const keyboardAPI = (navigator as Navigator & { keyboard?: Lock }).keyboard;
	const controls = new Controls(
		session,
		stage,
		screen,
		$("#touch-cursor"),
		signal,
	);
	const files = new Files(session.files);
	const filePanel = new FilePanel(files, signal);
	const toggle = $<HTMLButtonElement>("#toggle-control");
	const quality = $<HTMLSelectElement>("#quality");
	const shortcuts = $<HTMLSelectElement>("#shortcuts");
	const fullscreen = $<HTMLButtonElement>("#fullscreen");
	let hide: number | undefined;
	let lastFrame: number | undefined;
	let lockedKeys = false;
	let showingFiles = false;

	function toolbar(show = true) {
		toolbarArea.classList.toggle("visible", show);
		window.clearTimeout(hide);
		if (show && !filesOnly && matchMedia("(min-width:760px)").matches) {
			hide = window.setTimeout(() => {
				if (
					!toolbarArea.matches(":hover") &&
					!toolbarArea.contains(document.activeElement)
				)
					toolbar(false);
			}, 3000);
		}
	}

	function setControl(enabled: boolean) {
		if (controls.enabled && !enabled) controls.release();
		controls.enabled = enabled;
		toggle.textContent = enabled ? "控制" : "仅查看";
		toggle.setAttribute("aria-pressed", String(enabled));
		shortcuts.disabled = !enabled;
		paste.disabled = !enabled;
		for (const id of [
			"#touch-keyboard",
			"#touch-mode",
			"#touch-right",
			"#touch-escape",
		])
			$<HTMLButtonElement>(id).disabled = !enabled;
	}

	function openPanel(type: "files" | "clipboard") {
		panel.hidden = false;
		activity.classList.add("panel-open");
		$("#files-pane").hidden = type !== "files";
		$("#clipboard-pane").hidden = type !== "clipboard";
		$("#tab-files").classList.toggle("active", type === "files");
		$("#tab-clipboard").classList.toggle("active", type === "clipboard");
		if (type === "files" && !showingFiles) {
			showingFiles = true;
			void filePanel.open().finally(() => {
				showingFiles = false;
			});
		}
	}

	$("#connect-page").hidden = true;
	activity.hidden = false;
	activity.classList.toggle("files-only", filesOnly);
	activity.classList.remove("panel-open");
	$("#touch-mode").textContent = "触控板";
	$("#touch-cursor").hidden = true;
	screen.hidden = filesOnly;
	toggle.hidden = filesOnly;
	quality.hidden = filesOnly;
	shortcuts.hidden = filesOnly;
	$("#open-clipboard").hidden = filesOnly;
	$("#tab-clipboard").hidden = filesOnly;
	fullscreen.hidden = filesOnly || !activity.requestFullscreen;
	keyboardLock.hidden =
		filesOnly || !keyboardAPI?.lock || !activity.requestFullscreen;
	keyboardLock.textContent = "键盘锁定";
	quality.value = "0";
	clip.value = clipboard;
	copy.disabled = !clipboard;
	clipInput.value = "";
	$("#clipboard-status").textContent = "";
	panel.hidden = true;
	setControl(control && !filesOnly);
	updateCursor(cursor);
	updateSurface(locked, accessibility);
	if (filesOnly) openPanel("files");
	stage.focus({ preventScroll: true });
	toolbar();

	const refreshStats = () => {
		void session
			.stats()
			.then((stats) => {
				if (signal.aborted) return;
				const path = !stats.connected
					? "正在连接"
					: stats.relayed
						? "中继"
						: "直连";
				const delay =
					stats.delay !== undefined
						? `${Math.round(stats.delay)} ms`
						: stats.rtt !== undefined
							? `往返 ${Math.round(stats.rtt)} ms`
							: "";
				const fps =
					stats.fps !== undefined && !filesOnly
						? `${Math.round(stats.fps)} fps`
						: "";
				$("#values").textContent = [path, delay, fps]
					.filter(Boolean)
					.join(" · ");
			})
			.catch(() => {});
	};
	refreshStats();
	const timer = window.setInterval(refreshStats, 1000);
	if (screen.requestVideoFrameCallback && !filesOnly) {
		const frame: VideoFrameRequestCallback = (_, metadata) => {
			session.videoFrame(metadata);
			lastFrame = screen.requestVideoFrameCallback(frame);
		};
		lastFrame = screen.requestVideoFrameCallback(frame);
	}

	activity.addEventListener(
		"pointermove",
		(event) => {
			if (!matchMedia("(min-width:760px)").matches) return;
			if (event.clientY < 45 || toolbarArea.contains(event.target as Node))
				toolbar();
			else if (toolbarArea.classList.contains("visible") && hide === undefined)
				toolbar();
		},
		{ signal },
	);
	stage.addEventListener(
		"keydown",
		(event) => {
			if (event.code === "Escape" && !lockedKeys) toolbar();
		},
		{ signal },
	);
	stage.addEventListener(
		"controlerror",
		(event) => {
			surfaceStatus.textContent = label((event as CustomEvent).detail);
		},
		{ signal },
	);
	on("#toggle-control", () => {
		setControl(!controls.enabled);
		stage.focus({ preventScroll: true });
	});
	on("#open-files", () => openPanel("files"));
	on("#tab-files", () => openPanel("files"));
	on("#open-clipboard", () => openPanel("clipboard"));
	on("#tab-clipboard", () => openPanel("clipboard"));
	on("#close-panel", () => {
		panel.hidden = true;
		activity.classList.remove("panel-open");
		stage.focus({ preventScroll: true });
	});
	on("#disconnect", () => stopActivity?.());
	on("#copy-local", () => {
		void (async () => {
			try {
				if (navigator.clipboard?.writeText)
					await navigator.clipboard.writeText(clip.value);
				else {
					clip.select();
					if (!document.execCommand("copy"))
						throw new Error("请手动复制选中的文字");
				}
				$("#clipboard-status").textContent = "已复制到本机";
			} catch {
				clip.select();
				$("#clipboard-status").textContent = "请手动复制选中的文字";
			}
		})();
	});
	on("#paste-remote", () => {
		paste.disabled = true;
		$("#clipboard-status").textContent = "正在等待对方写入剪贴板";
		stage.focus({ preventScroll: true });
		void controls.paste(clipInput.value).then((applied) => {
			if (signal.aborted) return;
			paste.disabled = !controls.enabled;
			$("#clipboard-status").textContent = applied ? "已发到对方" : "发送失败";
		});
	});
	quality.addEventListener(
		"change",
		() => {
			session.quality(Number(quality.value) * 1_000_000, 0);
			stage.focus({ preventScroll: true });
		},
		{ signal },
	);
	shortcuts.addEventListener(
		"change",
		() => {
			const combinations: Record<string, string[]> = {
				secure: ["ControlLeft", "AltLeft", "Delete"],
				"switch-mac": ["MetaLeft", "Tab"],
				"switch-win": ["AltLeft", "Tab"],
				win: ["MetaLeft"],
				escape: ["Escape"],
			};
			if (combinations[shortcuts.value])
				controls.shortcut(...combinations[shortcuts.value]);
			shortcuts.value = "";
			stage.focus({ preventScroll: true });
		},
		{ signal },
	);
	on("#fullscreen", () => {
		void (
			document.fullscreenElement
				? document.exitFullscreen()
				: activity.requestFullscreen()
		).catch(() => {
			surfaceStatus.textContent = "此浏览器无法进入全屏";
		});
	});
	on("#keyboard-lock", () => {
		if (lockedKeys) {
			keyboardAPI?.unlock();
			lockedKeys = false;
			keyboardLock.textContent = "键盘锁定";
			updateSurface(locked, accessibility);
			return;
		}
		void (async () => {
			try {
				if (!document.fullscreenElement) await activity.requestFullscreen();
				await keyboardAPI?.lock();
				lockedKeys = true;
				keyboardLock.textContent = "解锁键盘";
				surfaceStatus.textContent = "已锁定键盘。按住 Esc 退出。";
				stage.focus({ preventScroll: true });
			} catch {
				surfaceStatus.textContent = "此浏览器无法锁定键盘，可使用组合键菜单";
			}
		})();
	});
	document.addEventListener(
		"fullscreenchange",
		() => {
			fullscreen.textContent = document.fullscreenElement ? "退出全屏" : "全屏";
			if (!document.fullscreenElement && lockedKeys) {
				keyboardAPI?.unlock();
				lockedKeys = false;
				keyboardLock.textContent = "键盘锁定";
				updateSurface(locked, accessibility);
			}
		},
		{ signal },
	);
	on("#touch-more", () => toolbar(!toolbarArea.classList.contains("visible")));
	on("#touch-mode", () => {
		$("#touch-mode").textContent = controls.toggleTouchMode()
			? "直接触控"
			: "触控板";
	});
	on("#touch-right", () => controls.click(1));
	on("#touch-escape", () => controls.shortcut("Escape"));
	on("#touch-keyboard", () => {
		keyboard.value = "";
		keyboard.focus();
	});
	keyboard.addEventListener(
		"keydown",
		(event) => {
			if (
				!event.isComposing &&
				["Enter", "Backspace", "Escape"].includes(event.code)
			) {
				event.preventDefault();
				controls.shortcut(event.code);
			}
		},
		{ signal },
	);
	keyboard.addEventListener(
		"input",
		(event) => {
			if ((event as InputEvent).isComposing) return;
			controls.text(keyboard.value);
			keyboard.value = "";
		},
		{ signal },
	);
	keyboard.addEventListener(
		"compositionend",
		() => {
			if (keyboard.value) controls.text(keyboard.value);
			keyboard.value = "";
		},
		{ signal },
	);
	stopActivity = (reason = "") => {
		stopActivity = undefined;
		controls.release();
		life.abort();
		files.close();
		keyboardAPI?.unlock();
		if (document.fullscreenElement)
			void document.exitFullscreen().catch(() => {});
		window.clearTimeout(hide);
		window.clearInterval(timer);
		if (lastFrame !== undefined) screen.cancelVideoFrameCallback(lastFrame);
		session.close();
		screen.srcObject = null;
		activity.hidden = true;
		$("#connect-page").hidden = false;
		showError(reason);
		password.focus();
	};
}

form.addEventListener("submit", (event) => {
	void connectSession(event);
});
$<HTMLButtonElement>("#cancel").onclick = () => attempt?.abort("cancel");
dialog.addEventListener("cancel", (event) => {
	event.preventDefault();
	attempt?.abort("cancel");
});
$<HTMLButtonElement>("#clear").onclick = () => {
	if (
		!store ||
		attempt ||
		!window.confirm("清除此浏览器的身份、最近连接和已记录的网页口令？")
	)
		return;
	void store
		.clear()
		.then(() => {
			clearForm();
			browserRecords?.postMessage("clear");
		})
		.catch((error) => showError(label(error)));
};
void initialize();
