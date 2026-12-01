import { sha256 } from "@noble/hashes/sha2";
import { bytesToHex } from "@noble/hashes/utils";
import { combine, text, utf8 } from "./bytes";
import {
	decodeFileFrame,
	encodeFileFrame,
	type FileEntry,
	type FileMessage,
	fileChunkSize,
	maxFileJSON,
	parseFileJSON,
	stringifyFileJSON,
} from "./file-wire";

type Sink = {
	write(data: Uint8Array<ArrayBuffer>): Promise<void>;
	close(): Promise<void>;
	abort(): Promise<void>;
};
type Progress = (done: number, total: number) => void;

const errors: Record<string, string> = {
	denied: "对方已关闭文件传输权限",
	not_found: "找不到文件或目录",
	exists: "同名文件已存在",
	permission: "操作系统拒绝访问",
	invalid: "路径或请求无效",
	canceled: "传输已取消",
	checksum: "文件大小或 SHA-256 校验失败",
	version: "文件传输协议版本不兼容",
	io: "文件读写失败",
};

function fileError(message: FileMessage) {
	return new Error(errors[message.error ?? ""] ?? "文件传输失败");
}

type Download = {
	id: number;
	entry: FileEntry;
	sink: Sink;
	progress: Progress;
	hash: ReturnType<typeof sha256.create>;
	size?: number;
	offset: number;
	checked: boolean;
	pending: Promise<void>;
	buffered: number;
	resolve: () => void;
	reject: (error: Error) => void;
};

export class Files {
	private nextID = 0;
	private requests = new Map<
		number,
		{
			resolve: (message: FileMessage) => void;
			reject: (error: Error) => void;
			timeout: number;
		}
	>();
	private downloadState?: Download;
	private uploadState?: { id: number; error?: Error };
	private fragments: Uint8Array[] = [];
	private fragmentSize = 0;
	private closed = false;

	constructor(private readonly channel: RTCDataChannel) {
		channel.addEventListener("message", ({ data }) => this.receive(data));
		channel.addEventListener("close", () => this.close(), { once: true });
	}

	close(message = "文件通道已断开") {
		this.closed = true;
		this.fragments = [];
		const error = new Error(message);
		for (const { reject, timeout } of this.requests.values()) {
			window.clearTimeout(timeout);
			reject(error);
		}
		this.requests.clear();
		this.downloadState?.reject(error);
		if (this.uploadState) this.uploadState.error = error;
	}

	async hello() {
		if ((await this.request({ op: "hello", version: 1 })).version !== 1)
			throw new Error(errors.version);
	}

	async home() {
		const message = await this.request({ op: "home" });
		if (!message.home || typeof message.home.dir !== "string")
			throw new Error("对方的主目录响应无效");
		return message.home;
	}

	async list(path: string) {
		const { listing } = await this.request({ op: "list", path });
		if (
			!listing ||
			typeof listing.path !== "string" ||
			!(listing.entries === null || Array.isArray(listing.entries))
		) {
			throw new Error("对方的文件列表无效");
		}
		return listing;
	}

	private request(message: FileMessage) {
		return new Promise<FileMessage>((resolve, reject) => {
			const id = ++this.nextID;
			if (this.closed || this.channel.readyState !== "open") {
				reject(new Error("文件通道已断开"));
				return;
			}
			const timeout = window.setTimeout(() => {
				this.requests.delete(id);
				reject(new Error("对方的文件响应超时"));
			}, 25_000);
			this.requests.set(id, { resolve, reject, timeout });
			try {
				this.channel.send(stringifyFileJSON({ id, ...message }));
			} catch (error) {
				this.requests.delete(id);
				window.clearTimeout(timeout);
				reject(error);
			}
		});
	}

	private receive(data: unknown) {
		if (this.closed) return;
		try {
			if (typeof data === "string") {
				const fragments = this.fragments;
				this.fragments = [];
				this.fragmentSize = 0;
				this.receiveMessage(
					parseFileJSON(
						fragments.length
							? text.decode(combine(...fragments, utf8.encode(data)))
							: data,
					),
				);
			} else if (data instanceof ArrayBuffer) {
				const frame = decodeFileFrame(new Uint8Array(data));
				if (frame.kind === 2) {
					this.fragmentSize += frame.data.length;
					if (
						!frame.data.length ||
						this.fragmentSize > maxFileJSON ||
						this.fragments.length >= 4096
					) {
						throw new Error("文件列表超过协议限制");
					}
					this.fragments.push(frame.data);
				} else {
					this.receiveBlock(frame.transfer, frame.offset, frame.data);
				}
			}
		} catch (error) {
			this.close(error instanceof Error ? error.message : "文件协议消息无效");
		}
	}

	private receiveMessage(message: FileMessage) {
		if (message.id !== undefined && typeof message.ok === "boolean") {
			const request = this.requests.get(message.id);
			if (!request) return;
			this.requests.delete(message.id);
			window.clearTimeout(request.timeout);
			if (message.ok) request.resolve(message);
			else request.reject(fileError(message));
			return;
		}
		const upload = this.uploadState;
		if (
			upload &&
			message.transfer === upload.id &&
			(message.op === "file_error" || message.op === "abort")
		) {
			upload.error = fileError(message);
		}
		const transfer = this.downloadState;
		if (!transfer || transfer.id !== message.transfer) return;
		switch (message.op) {
			case "file":
				if (
					transfer.size !== undefined ||
					message.rel !== transfer.entry.name ||
					!Number.isSafeInteger(message.size ?? 0) ||
					(message.size ?? 0) < 0
				) {
					transfer.reject(new Error("对方发送了意外的文件"));
				} else {
					transfer.size = message.size ?? 0;
				}
				break;
			case "end":
				if (message.error) transfer.reject(fileError(message));
				else if (
					message.rel !== transfer.entry.name ||
					transfer.checked ||
					transfer.size !== transfer.offset ||
					message.sha256 !== bytesToHex(transfer.hash.digest())
				) {
					transfer.reject(new Error(errors.checksum));
				} else {
					transfer.checked = true;
				}
				break;
			case "done":
				if (
					!transfer.checked ||
					message.files !== 1 ||
					(message.size ?? 0) !== transfer.offset
				) {
					transfer.reject(new Error(errors.checksum));
				} else {
					transfer.pending.then(transfer.resolve, transfer.reject);
				}
				break;
			case "skip":
			case "abort":
				transfer.reject(fileError(message));
				break;
			case "dir":
				transfer.reject(new Error("请选择单个文件下载"));
		}
	}

	private receiveBlock(id: bigint, offset: bigint, data: Uint8Array) {
		const transfer = this.downloadState;
		if (!transfer || id !== BigInt(transfer.id)) return;
		if (
			transfer.size === undefined ||
			offset !== BigInt(transfer.offset) ||
			!data.length ||
			data.length > fileChunkSize ||
			transfer.offset + data.length > transfer.size ||
			transfer.buffered + data.length > 64 << 20
		) {
			transfer.reject(new Error("下载的数据超出限制或顺序异常"));
			return;
		}
		const block = Uint8Array.from(data);
		transfer.hash.update(block);
		transfer.offset += block.length;
		transfer.buffered += block.length;
		const completed = transfer.offset;
		const total = transfer.size;
		transfer.pending = transfer.pending.then(async () => {
			if (this.downloadState !== transfer) return;
			await transfer.sink.write(block);
			transfer.buffered -= block.length;
			transfer.progress(completed, total);
		});
		transfer.pending.catch(transfer.reject);
	}

	async download(entry: FileEntry, sink: Sink, progress: Progress) {
		if (entry.is_dir || this.downloadState || this.uploadState) {
			await sink.abort();
			throw new Error("请逐个传输文件");
		}
		const id = ++this.nextID;
		let timer: number | undefined;
		let complete: Promise<void> | undefined;
		try {
			complete = new Promise<void>((resolve, reject) => {
				this.downloadState = {
					id,
					entry,
					sink,
					progress: (done, total) => {
						window.clearTimeout(timer);
						timer = window.setTimeout(
							() => reject(new Error("下载数据超时")),
							45_000,
						);
						progress(done, total);
					},
					hash: sha256.create(),
					offset: 0,
					checked: false,
					pending: Promise.resolve(),
					buffered: 0,
					resolve,
					reject,
				};
				timer = window.setTimeout(
					() => reject(new Error("下载数据超时")),
					45_000,
				);
			});
			// A fast peer can send data and finish before the download reply is awaited.
			const response = this.request({
				op: "download",
				path: entry.path,
				transfer: id,
			}).then((reply) => {
				if (
					reply.transfer !== id ||
					reply.name !== entry.name ||
					reply.files !== 1
				)
					throw new Error("对方发送了意外的文件");
			});
			await Promise.all([response, complete]);
			await sink.close();
		} catch (error) {
			this.downloadState = undefined;
			void this.request({ op: "cancel", transfer: id }).catch(() => {});
			await sink.abort().catch(() => {});
			throw error;
		} finally {
			this.downloadState = undefined;
			window.clearTimeout(timer);
		}
	}

	async upload(file: File, folder: string, progress: Progress) {
		if (this.uploadState || this.downloadState)
			throw new Error("请逐个传输文件");
		const state: NonNullable<Files["uploadState"]> = { id: ++this.nextID };
		this.uploadState = state;
		const hash = sha256.create();
		try {
			await this.request({
				op: "upload_begin",
				transfer: state.id,
				dir: folder,
				rel: file.name,
				size: file.size || undefined,
				mode: 0o644,
				mtime: file.lastModified
					? BigInt(file.lastModified) * 1_000_000n
					: undefined,
			});
			for (let offset = 0; offset < file.size; ) {
				if (state.error) throw state.error;
				await this.drain();
				const data = new Uint8Array(
					await file.slice(offset, offset + fileChunkSize).arrayBuffer(),
				);
				hash.update(data);
				this.channel.send(
					encodeFileFrame({
						kind: 1,
						transfer: BigInt(state.id),
						offset: BigInt(offset),
						data,
					}),
				);
				offset += data.length;
				progress(offset, file.size);
			}
			const result = await this.request({
				op: "end",
				transfer: state.id,
				rel: file.name,
				size: file.size || undefined,
				sha256: bytesToHex(hash.digest()),
			});
			if (state.error) throw state.error;
			return result.name ?? file.name;
		} catch (error) {
			void this.request({ op: "cancel", transfer: state.id }).catch(() => {});
			throw error;
		} finally {
			this.uploadState = undefined;
		}
	}

	private async drain() {
		if (this.channel.bufferedAmount < 4 << 20) return;
		const deadline = performance.now() + 30_000;
		this.channel.bufferedAmountLowThreshold = 1 << 20;
		while (this.channel.bufferedAmount > 1 << 20) {
			if (this.closed || performance.now() > deadline)
				throw new Error("上传数据超时");
			await new Promise((resolve) => window.setTimeout(resolve, 25));
		}
	}
}
