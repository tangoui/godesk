import {
	decodeAuthResult,
	deviceCode,
	passwordFrame,
	viewerClaim,
} from "./auth";
import { text, utf8, view } from "./bytes";
import { type InputEvent, inputFrame } from "./input";
import {
	clipboardFrames,
	ClipboardAssembler,
	clockFrame,
	decodeMeta,
	qualityFrame,
} from "./meta";
import { type ConnectionOptions, openSignaling } from "./signaling";

const nanos = (milliseconds: number) =>
	BigInt(Math.round(milliseconds * 1000)) * 1000n;
const now = () => nanos(performance.timeOrigin + performance.now());

type ClockSample = { offset: bigint; rtt: bigint };
type FrameInfo = VideoFrameCallbackMetadata & { rtpTimestamp?: number };
type Status = "identity" | "password" | "approval";
type SessionEvents = {
	status: (status: Status) => void;
	stream: (stream: MediaStream) => void;
	clipboard: (text: string) => void;
	cursor: (shape: number) => void;
	lock: (state: number) => void;
	accessibility: (allowed: boolean) => void;
	closed: (reason: string) => void;
};

function bounded<T>(
	promise: Promise<T>,
	signal: AbortSignal,
	time: number,
	message: string,
) {
	return new Promise<T>((resolve, reject) => {
		let timer: number;
		const cleanup = () => {
			window.clearTimeout(timer);
			signal.removeEventListener("abort", canceled);
		};
		const canceled = () => {
			cleanup();
			reject(signal.reason);
		};
		if (signal.aborted) return canceled();
		signal.addEventListener("abort", canceled, { once: true });
		timer = window.setTimeout(() => {
			cleanup();
			reject(new Error(message));
		}, time);
		promise.then(
			(value) => {
				cleanup();
				resolve(value);
			},
			(error) => {
				cleanup();
				reject(error);
			},
		);
	});
}

export class Session {
	private readonly pc: RTCPeerConnection;
	private readonly cancel = new AbortController();
	private readonly move: RTCDataChannel;
	private readonly input: RTCDataChannel;
	private readonly meta: RTCDataChannel;
	readonly files: RTCDataChannel;
	private readonly clips = new ClipboardAssembler();
	private clipID = 0;
	private clipResult?: { id: number; reply: (applied: boolean) => void };
	private ping?: number;
	private disconnected?: number;
	private active = false;
	private samples: ClockSample[] = [];
	private captures = new Map<number, bigint>();
	private displayed: { rtp: number; time: bigint }[] = [];
	private delay?: number;
	code = "";
	hostOS = "";

	private constructor(
		iceServers: RTCIceServer[],
		relayOnly: boolean,
		mode: ConnectionOptions["mode"],
		private readonly events: SessionEvents,
	) {
		this.pc = new RTCPeerConnection({
			iceServers,
			iceTransportPolicy: relayOnly ? "relay" : "all",
		});
		this.move = this.pc.createDataChannel("input-move", {
			ordered: false,
			maxRetransmits: 0,
		});
		this.input = this.pc.createDataChannel("input");
		this.meta = this.pc.createDataChannel("meta");
		this.files = this.pc.createDataChannel("files");
		for (const channel of [this.move, this.input, this.meta, this.files]) {
			channel.binaryType = "arraybuffer";
			channel.addEventListener("close", () => this.end("对方已断开连接"));
			channel.addEventListener("error", () =>
				this.end("数据通道已关闭，请重新连接"),
			);
		}
		this.pc.addEventListener("connectionstatechange", () => {
			window.clearTimeout(this.disconnected);
			const state = this.pc.connectionState;
			if (state === "failed") this.end("WebRTC 连接失败，请检查网络或中继配置");
			if (state === "disconnected")
				this.disconnected = window.setTimeout(
					() => this.end("网络连接已中断"),
					7_000,
				);
		});
		this.pc.addEventListener("track", (event) =>
			events.stream(event.streams[0] ?? new MediaStream([event.track])),
		);
		if (mode === "desktop")
			this.pc.addTransceiver("video", { direction: "recvonly" });
	}

	static async connect(
		options: ConnectionOptions,
		events: SessionEvents,
	): Promise<Session> {
		const codecs = RTCRtpReceiver.getCapabilities?.("video")?.codecs;
		if (
			options.mode === "desktop" &&
			codecs &&
			!codecs.some((codec) => codec.mimeType.toLowerCase() === "video/h264")
		) {
			throw new Error(
				"当前浏览器未启用 H.264 视频。可改用支持 H.264 的浏览器，或选择传文件。",
			);
		}
		const signal = await openSignaling(options);
		let session: Session | undefined;
		try {
			session = new Session(
				signal.iceServers,
				signal.relayOnly,
				options.mode,
				events,
			);
			const peer = session;
			const cancel = () => peer.close();
			options.signal.addEventListener("abort", cancel, { once: true });
			try {
				options.signal.throwIfAborted();
				await peer.handshake(options, signal.answer);
			} finally {
				options.signal.removeEventListener("abort", cancel);
			}
			return peer;
		} catch (error) {
			session?.close();
			throw error;
		} finally {
			signal.close();
		}
	}

	private async handshake(
		options: ConnectionOptions,
		answerSignal: (
			offer: RTCSessionDescriptionInit,
		) => Promise<{ answer: string; key: string }>,
	) {
		const signal = this.cancel.signal;
		await this.pc.setLocalDescription(await this.pc.createOffer());
		if (this.pc.iceGatheringState !== "complete") {
			const gathering = new AbortController();
			const ready = new Promise<void>((resolve) => {
				this.pc.addEventListener(
					"icegatheringstatechange",
					() => {
						if (this.pc.iceGatheringState === "complete") resolve();
					},
					{ signal: gathering.signal },
				);
			});
			try {
				// Send the candidates already gathered when a TURN service is slow.
				await bounded(
					Promise.race([
						ready,
						new Promise<void>((resolve) => {
							const timer = window.setTimeout(resolve, 8_000);
							gathering.signal.addEventListener(
								"abort",
								() => window.clearTimeout(timer),
								{ once: true },
							);
						}),
					]),
					signal,
					9_000,
					"ICE 候选收集超时",
				);
			} finally {
				gathering.abort();
			}
		}
		const offer = this.pc.localDescription;
		if (!offer) throw new Error("无法生成 WebRTC 请求");
		const { answer, key } = await answerSignal({
			type: offer.type,
			sdp: offer.sdp,
		});
		this.code = deviceCode(key);
		this.events.status("password");
		let resolveAdmission: () => void = () => {};
		const admission = new Promise<void>((resolve) => {
			resolveAdmission = resolve;
		});
		let passwordOK = false;
		this.meta.addEventListener("message", ({ data }) => {
			if (!(data instanceof ArrayBuffer)) return;
			const frame = new Uint8Array(data);
			const result = decodeAuthResult(frame);
			if (result && !passwordOK) {
				if (!result.ok) this.end(result.error);
				else {
					passwordOK = true;
					this.events.status("approval");
				}
				return;
			}
			if (frame.length <= 24 && frame[0] === 0x57 && passwordOK) {
				this.hostOS = text.decode(frame.subarray(1));
				this.active = true;
				resolveAdmission();
				return;
			}
			this.receiveMeta(frame);
		});
		const ready = Promise.all(
			[this.move, this.input, this.meta, this.files].map((channel) =>
				channel.readyState === "open"
					? Promise.resolve()
					: new Promise<void>((resolve) => {
							channel.addEventListener("open", () => resolve(), {
								once: true,
								signal,
							});
						}),
			),
		);
		await this.pc.setRemoteDescription({ type: "answer", sdp: answer });
		await bounded(ready, signal, 20_000, "WebRTC 数据通道未就绪，请检查网络");
		this.meta.send(viewerClaim(options.seed, key, offer.sdp, answer));
		this.meta.send(passwordFrame(options.password, offer.sdp, answer));
		await bounded(admission, signal, 70_000, "等待对方确认超时");
		let remaining = 3;
		const ping = () => {
			if (this.meta.readyState !== "open") return;
			this.meta.send(clockFrame(now()));
			this.ping = window.setTimeout(ping, --remaining > 0 ? 100 : 1000);
		};
		ping();
	}

	private receiveMeta(frame: Uint8Array) {
		const meta = decodeMeta(frame);
		if (meta?.type === "bye") {
			this.end(meta.reason || "对方已断开连接");
			return;
		}
		if (!this.active) return;
		if (frame[0] === 0x56 && frame.length === 6 && frame[1] <= 1) {
			const pending = this.clipResult;
			if (pending && view(frame).getUint32(2) === pending.id)
				pending.reply(frame[1] === 1);
		}
		if (frame[0] === 0x78) {
			const text = this.clips.receive(frame);
			if (text !== undefined) this.events.clipboard(text);
		}
		switch (meta?.type) {
			case "cursor":
				this.events.cursor(meta.shape);
				break;
			case "lock":
				this.events.lock(meta.state);
				break;
			case "accessibility":
				this.events.accessibility(meta.allowed);
				break;
			case "capture":
				this.captures.set(meta.rtp, meta.time);
				if (this.captures.size > 512) {
					const oldest = this.captures.keys().next().value;
					if (oldest !== undefined) this.captures.delete(oldest);
				}
				break;
			case "pong": {
				const rtt = now() - meta.sent;
				if (rtt < 0n || rtt > 10_000_000_000n) break;
				this.samples.push({ offset: meta.remote - meta.sent - rtt / 2n, rtt });
				if (this.samples.length > 10) this.samples.shift();
			}
		}
	}

	videoFrame(metadata: FrameInfo) {
		if (metadata.rtpTimestamp === undefined) return;
		this.displayed.push({
			rtp: metadata.rtpTimestamp,
			time: nanos(performance.timeOrigin + metadata.expectedDisplayTime),
		});
		if (this.displayed.length > 180) this.displayed.shift();
	}

	async stats() {
		const reports = await this.pc.getStats();
		let relayed = false;
		let connected = false;
		let fps: number | undefined;
		for (const entry of reports.values()) {
			if (entry.type === "inbound-rtp" && entry.kind === "video")
				fps = entry.framesPerSecond;
			if (entry.type !== "transport" || !entry.selectedCandidatePairId)
				continue;
			const pair = reports.get(entry.selectedCandidatePairId);
			if (!pair) continue;
			connected = true;
			relayed = ["localCandidateId", "remoteCandidateId"].some(
				(field) => reports.get(pair[field])?.candidateType === "relay",
			);
		}
		const clock = this.samples.reduce<ClockSample | undefined>(
			(best, sample) => (!best || sample.rtt < best.rtt ? sample : best),
			undefined,
		);
		if (clock) {
			const matched = [...this.displayed]
				.reverse()
				.find((frame) => this.captures.has(frame.rtp));
			const captured = matched ? this.captures.get(matched.rtp) : undefined;
			if (matched && captured !== undefined)
				this.delay = Math.max(
					0,
					Number(matched.time - captured + clock.offset) / 1_000_000,
				);
		}
		return {
			connected,
			relayed,
			fps,
			delay: this.delay,
			rtt: clock ? Number(clock.rtt) / 1_000_000 : undefined,
		};
	}

	sendInput(event: InputEvent) {
		if (!this.active) return;
		const channel = event.type === "move" ? this.move : this.input;
		if (
			channel.readyState === "open" &&
			(event.type !== "move" || channel.bufferedAmount < 8192)
		)
			channel.send(inputFrame(event));
	}

	async clipboard(text: string) {
		if (!this.active) throw new Error("会话已断开");
		if (this.clipResult) throw new Error("正在等待对方写入剪贴板");
		const id = ++this.clipID;
		const frames = clipboardFrames(id, text);
		try {
			const result = new Promise<boolean>((reply) => {
				this.clipResult = { id, reply };
			});
			for (const frame of frames) this.meta.send(frame);
			if (
				!(await bounded(
					result,
					this.cancel.signal,
					5000,
					"等待对方写入剪贴板超时",
				))
			) {
				throw new Error("对方未能写入剪贴板，请检查权限");
			}
		} finally {
			this.clipResult = undefined;
		}
	}

	quality(bitrate: number, fps: number) {
		if (this.active) this.meta.send(qualityFrame(bitrate, fps));
	}

	private end(reason: string) {
		if (this.cancel.signal.aborted) return;
		const wasActive = this.active;
		this.shutdown(reason);
		if (wasActive) this.events.closed(reason);
	}

	private shutdown(reason: string) {
		this.active = false;
		this.cancel.abort(new Error(reason));
		window.clearTimeout(this.ping);
		window.clearTimeout(this.disconnected);
		this.pc.close();
	}

	close() {
		if (this.cancel.signal.aborted) return;
		if (this.meta.readyState === "open") {
			this.meta.send(utf8.encode("b"));
		}
		this.shutdown("已取消连接");
	}
}
