import { deviceCode, verifyAnswer, verifyRemoteAnswer } from "./auth";

type Signal = {
	type?: string;
	error?: string;
	version?: number;
	hostKey?: string;
	hostSig?: string;
	sdp?: RTCSessionDescriptionInit;
	ice?: Array<{ urls: string[]; username?: string; credential?: string }>;
	relayOnly?: boolean;
};

export type ConnectionOptions = {
	lan: boolean;
	code: string;
	password: string;
	webToken: string;
	mode: "desktop" | "files";
	seed: Uint8Array;
	signal: AbortSignal;
	checkLAN: (key: string, code: string, signal: AbortSignal) => Promise<void>;
	rememberLAN: (key: string) => Promise<void>;
};

class Signaling {
	private socket: WebSocket;
	private inbox: Signal[] = [];
	private response?: (value: Signal) => void;
	private failure = new AbortController();
	readonly opened: Promise<void>;

	constructor(options: ConnectionOptions) {
		const url = new URL(options.lan ? "/v1/lan" : "/v1/web", location.href);
		url.protocol = location.protocol === "https:" ? "wss:" : "ws:";
		this.socket = new WebSocket(url);
		options.signal.addEventListener("abort", this.close, {
			once: true,
			signal: this.failure.signal,
		});
		this.socket.addEventListener(
			"close",
			() => this.failure.abort(new Error("信令连接已关闭，请检查网络")),
			{ once: true },
		);
		this.socket.addEventListener(
			"error",
			() =>
				this.failure.abort(new Error("无法连接信令服务，请检查网络或稍后重试")),
			{ once: true },
		);
		this.opened = new Promise((resolve, reject) => {
			this.failure.signal.addEventListener(
				"abort",
				() => reject(this.failure.signal.reason),
				{ once: true },
			);
			this.socket.addEventListener("open", () => resolve(), { once: true });
		});
		this.socket.addEventListener("message", ({ data }) => {
			try {
				if (typeof data !== "string" || data.length > 256 << 10)
					throw new Error("信令消息无效");
				const message: Signal = JSON.parse(data);
				if (!message || typeof message !== "object")
					throw new Error("信令消息无效");
				if (this.response) this.response(message);
				else if (this.inbox.length < 2) this.inbox.push(message);
				else throw new Error("信令消息过多");
			} catch (error) {
				this.failure.abort(error);
				this.close();
			}
		});
	}

	get signal() {
		return this.failure.signal;
	}

	send(message: object) {
		this.socket.send(JSON.stringify(message));
	}

	async read(): Promise<Signal> {
		// A final answer or error can be immediately followed by a close frame.
		const message =
			this.inbox.shift() ??
			(await new Promise<Signal>((resolve, reject) => {
				const signal = this.failure.signal;
				if (signal.aborted) {
					reject(signal.reason);
					return;
				}
				const fail = () => {
					this.response = undefined;
					reject(signal.reason);
				};
				signal.addEventListener("abort", fail, { once: true });
				this.response = (value) => {
					signal.removeEventListener("abort", fail);
					this.response = undefined;
					resolve(value);
				};
			}));
		if (message.type === "error")
			throw new Error(message.error || "信令服务拒绝连接");
		return message;
	}

	close = () => {
		this.failure.abort(new Error("信令连接已关闭"));
		this.socket.close();
	};
}

export function browserInfo(userAgent = navigator.userAgent) {
	const browser = /Edg[eAiOS]*\//.test(userAgent)
		? "Edge"
		: /(?:Firefox|FxiOS)\//.test(userAgent)
			? "Firefox"
			: /(?:Chrome|CriOS)\//.test(userAgent)
				? "Chrome"
				: /Chromium\//.test(userAgent)
					? "Chromium"
					: /Safari\//.test(userAgent)
						? "Safari"
						: "其他浏览器";
	const os = /Android/.test(userAgent)
		? "Android"
		: /iPhone|iPad|iPod/.test(userAgent) ||
				(/Macintosh/.test(userAgent) && navigator.maxTouchPoints > 1)
			? "iOS"
			: /Windows/.test(userAgent)
				? "Windows"
				: /Mac OS/.test(userAgent)
					? "macOS"
					: /CrOS/.test(userAgent)
						? "ChromeOS"
						: /Linux/.test(userAgent)
							? "Linux"
							: "其他系统";
	return { browser, os };
}

export async function openSignaling(options: ConnectionOptions) {
	options.signal.throwIfAborted();
	const exchange = new Signaling(options);
	const timeout = window.setTimeout(
		exchange.close,
		options.lan ? 145_000 : 33_000,
	);
	const close = () => {
		window.clearTimeout(timeout);
		exchange.close();
	};
	try {
		await exchange.opened;
		let key = "";
		let iceServers: RTCIceServer[] = [];
		let relayOnly = false;
		if (options.lan) {
			const hello = await exchange.read();
			if (hello.version !== 2 || !hello.hostKey)
				throw new Error("对方不支持网页版局域网信令");
			key = hello.hostKey;
			await options.checkLAN(key, deviceCode(key), exchange.signal);
		} else {
			exchange.send({
				type: "web_join",
				code: options.code,
				webToken: options.webToken,
			});
			const ready = await exchange.read();
			if (ready.type !== "ready") throw new Error("跨网服务响应无效");
			iceServers = ready.ice ?? [];
			relayOnly = ready.relayOnly === true;
		}
		return {
			iceServers,
			relayOnly,
			close,
			async answer(offer: RTCSessionDescriptionInit) {
				exchange.send({
					type: "offer",
					mode: options.mode,
					sdp: offer,
					...browserInfo(),
				});
				const response = await exchange.read();
				if (response.sdp?.type !== "answer" || !response.sdp.sdp || !offer.sdp)
					throw new Error("对方应答无效");
				const answer = response.sdp.sdp;
				if (!options.lan)
					return verifyRemoteAnswer(offer.sdp, answer, options.code);
				if (response.hostKey !== key)
					throw new Error("对方身份与声明不符，已断开");
				verifyAnswer(offer.sdp, answer, key, response.hostSig ?? "");
				await options.rememberLAN(key);
				return { key, answer };
			},
		};
	} catch (error) {
		close();
		throw error;
	}
}
