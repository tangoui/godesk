import { combine, text, utf8, view } from "./bytes";

const maxClipboard = 1 << 20;
const clipboardChunk = 16 << 10;

export function clipboardFrames(
	id: number,
	value: string,
): Uint8Array<ArrayBuffer>[] {
	const bytes = utf8.encode(value);
	if (bytes.length > maxClipboard) throw new Error("剪贴板文字超过 1 MiB");
	const frames = [];
	for (
		let offset = 0;
		offset < Math.max(1, bytes.length);
		offset += clipboardChunk
	) {
		const end = Math.min(bytes.length, offset + clipboardChunk);
		const header = Uint8Array.of(
			0x78,
			0,
			0,
			0,
			0,
			Number(end === bytes.length),
		);
		view(header).setUint32(1, id);
		frames.push(combine(header, bytes.subarray(offset, end)));
	}
	return frames;
}

export class ClipboardAssembler {
	private id?: number;
	private chunks: Uint8Array[] = [];
	private size = 0;

	receive(frame: Uint8Array): string | undefined {
		if (frame.length < 6 || frame[0] !== 0x78 || frame[5] > 1) return;
		const id = view(frame).getUint32(1);
		if (id !== this.id) {
			this.id = id;
			this.size = 0;
			this.chunks = [];
		}
		const chunk = frame.subarray(6);
		this.size += chunk.length;
		if (this.size > maxClipboard) this.chunks = [];
		else if (chunk.length) this.chunks.push(chunk);
		if (frame[5] !== 1) return;
		const result =
			this.size <= maxClipboard
				? text.decode(combine(...this.chunks))
				: undefined;
		this.id = undefined;
		this.chunks = [];
		return result;
	}
}

export function qualityFrame(
	bitrate: number,
	fps: number,
): Uint8Array<ArrayBuffer> {
	const frame = Uint8Array.of(0x71, 0, 0, 0, 0, 0, 0);
	view(frame).setUint32(1, Math.max(0, Math.min(bitrate, 0xffffffff)));
	view(frame).setUint16(5, Math.max(0, Math.min(fps, 0xffff)));
	return frame;
}

export function clockFrame(time: bigint): Uint8Array<ArrayBuffer> {
	const frame = Uint8Array.of(0x70, 0, 0, 0, 0, 0, 0, 0, 0);
	view(frame).setBigInt64(1, time);
	return frame;
}

export function decodeMeta(frame: Uint8Array) {
	switch (frame[0]) {
		case 0x61:
			if (frame.length === 2 && frame[1] <= 1)
				return { type: "accessibility" as const, allowed: frame[1] === 1 };
			break;
		case 0x62:
			return { type: "bye" as const, reason: text.decode(frame.subarray(1)) };
		case 0x63:
			if (frame.length === 13)
				return {
					type: "capture" as const,
					rtp: view(frame).getUint32(1),
					time: view(frame).getBigInt64(5),
				};
			break;
		case 0x6f:
			if (frame.length === 17)
				return {
					type: "pong" as const,
					sent: view(frame).getBigInt64(1),
					remote: view(frame).getBigInt64(9),
				};
			break;
		case 0x98:
			if (frame.length === 2 && frame[1] > 0 && frame[1] <= 10)
				return { type: "lock" as const, state: frame[1] };
			break;
		case 0x9b:
			if (frame.length === 2)
				return { type: "cursor" as const, shape: frame[1] };
			break;
	}
}
