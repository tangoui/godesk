import { element } from "./dom";
import type { FileEntry, FileListing } from "./protocol/file-wire";
import type { Files } from "./protocol/files";

type Saver = {
	showSaveFilePicker?: (options: {
		suggestedName: string;
	}) => Promise<{ createWritable(): Promise<FileSystemWritableFileStream> }>;
};

const saver: Saver = window as unknown as Saver;
const size = (bytes: number) =>
	bytes < 1024
		? `${bytes} B`
		: bytes < 1024 ** 2
			? `${(bytes / 1024).toFixed(1)} KB`
			: `${(bytes / 1024 ** 2).toFixed(1)} MB`;

export class FilePanel {
	private listing?: FileListing;
	private ready = false;
	private busy = false;
	// Resolves when the current folder load or transfer finishes, so files
	// chosen meanwhile are uploaded afterwards instead of being dropped.
	private idle: Promise<void> = Promise.resolve();
	private status = element<HTMLOutputElement>("#transfer-status");
	private progress = element<HTMLProgressElement>("#transfer-progress");
	private list = element("#file-list");
	private path = element("#file-path");
	private parent = element<HTMLButtonElement>("#parent");
	private upload = element<HTMLInputElement>("#upload");
	private drop = element<HTMLElement>("#drop");

	constructor(
		private readonly files: Files,
		private readonly signal: AbortSignal,
	) {
		const opts = { signal };
		this.list.replaceChildren();
		this.path.textContent = "";
		this.status.value = "";
		this.progress.hidden = true;
		this.parent.disabled = true;
		this.upload.disabled = true;
		this.upload.value = "";
		element<HTMLElement>("#download-hint").hidden = Boolean(
			saver.showSaveFilePicker,
		);
		this.parent.addEventListener(
			"click",
			() => {
				if (this.listing?.parent) void this.open(this.listing.parent);
			},
			opts,
		);
		this.upload.addEventListener(
			"change",
			() => {
				const files = Array.from(this.upload.files ?? []);
				this.upload.value = "";
				if (files.length) void this.send(files);
			},
			opts,
		);
		this.drop.addEventListener(
			"dragover",
			(event) => {
				event.preventDefault();
				this.drop.classList.add("dragging");
			},
			opts,
		);
		this.drop.addEventListener(
			"dragleave",
			() => this.drop.classList.remove("dragging"),
			opts,
		);
		this.drop.addEventListener(
			"drop",
			(event) => {
				event.preventDefault();
				this.drop.classList.remove("dragging");
				if (event.dataTransfer?.files.length)
					void this.send(Array.from(event.dataTransfer.files));
			},
			opts,
		);
	}

	async open(path?: string) {
		if (this.busy) return;
		await this.run(async () => this.render(path), "正在读取文件");
	}

	private async render(path?: string) {
		if (!this.ready) {
			await this.files.hello();
			this.ready = true;
		}
		const listing = await this.files.list(
			path ?? (await this.files.home()).dir,
		);
		if (this.signal.aborted) return;
		this.listing = listing;
		this.path.textContent = listing.path;
		const entries = listing.entries ?? [];
		const rows = entries.map((entry) => {
			const row = document.createElement("button");
			const name = document.createElement("span");
			const detail = document.createElement("small");
			row.className = "file-entry";
			row.type = "button";
			name.textContent = entry.name;
			detail.textContent = entry.is_dir ? "目录 ›" : size(entry.size ?? 0);
			row.append(name, detail);
			row.addEventListener(
				"click",
				() => {
					if (entry.is_dir) void this.open(entry.path);
					else void this.download(entry);
				},
				{ signal: this.signal },
			);
			return row;
		});
		this.list.replaceChildren(...rows);
		if (entries.length === 0 || listing.truncated) {
			const note = document.createElement("p");
			note.className = "hint";
			note.textContent = listing.truncated
				? "目录较大，仅显示前 5000 项"
				: "此目录为空";
			this.list.append(note);
		}
	}

	private async run(work: () => Promise<void>, label: string) {
		if (this.busy || this.signal.aborted) return;
		this.busy = true;
		let finish = () => {};
		this.idle = new Promise((resolve) => {
			finish = resolve;
		});
		this.parent.disabled = true;
		this.upload.disabled = true;
		this.progress.hidden = true;
		this.status.value = label;
		try {
			await work();
			if (!this.signal.aborted && this.status.value === label)
				this.status.value = "";
		} catch (error) {
			if (!this.signal.aborted)
				this.status.value =
					error instanceof Error ? error.message : "文件操作失败";
		} finally {
			this.busy = false;
			finish();
			if (!this.signal.aborted) {
				this.parent.disabled = !this.listing?.parent;
				this.upload.disabled = !this.listing;
			}
		}
	}

	private meter(name: string) {
		return (done: number, total: number) => {
			if (this.signal.aborted) return;
			this.progress.hidden = false;
			this.progress.value = total ? done / total : 1;
			this.status.value = `${name} · ${size(done)} / ${size(total)}`;
		};
	}

	private async send(files: File[]) {
		while (this.busy && !this.signal.aborted) await this.idle;
		if (!this.listing || this.signal.aborted) return;
		const folder = this.listing.path;
		await this.run(async () => {
			for (const file of files)
				await this.files.upload(file, folder, this.meter(`↑ ${file.name}`));
			if (this.signal.aborted) return;
			this.status.value =
				files.length === 1
					? `已上传 ${files[0].name}`
					: `已上传 ${files.length} 个文件`;
			await this.render(folder);
		}, "准备上传");
	}

	private async download(entry: FileEntry) {
		await this.run(async () => {
			if (saver.showSaveFilePicker) {
				const writable = await (
					await saver.showSaveFilePicker({ suggestedName: entry.name })
				).createWritable();
				await this.files.download(
					entry,
					writable,
					this.meter(`↓ ${entry.name}`),
				);
			} else {
				if ((entry.size ?? 0) >= 2 ** 31)
					throw new Error("此浏览器支持内存下载，请选择小于 2 GB 的文件");
				const parts: BlobPart[] = [];
				let size = 0;
				await this.files.download(
					entry,
					{
						async write(data) {
							size += data.length;
							if (size >= 2 ** 31) throw new Error("文件超过内存下载上限");
							parts.push(data);
						},
						async close() {
							const url = URL.createObjectURL(
								new Blob(parts, { type: "application/octet-stream" }),
							);
							const link = document.createElement("a");
							link.href = url;
							link.download = entry.name;
							document.body.append(link);
							link.click();
							link.remove();
							window.setTimeout(() => URL.revokeObjectURL(url), 60_000);
						},
						async abort() {
							parts.length = 0;
						},
					},
					this.meter(`↓ ${entry.name}`),
				);
			}
			if (!this.signal.aborted)
				this.status.value = `已下载 ${entry.name}，SHA-256 校验通过`;
		}, "准备下载");
	}
}
