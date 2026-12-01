import { parse, stringify } from "lossless-json";
import { view } from "./bytes";

export const fileChunkSize = 63 << 10;
export const maxFileJSON = 32 << 20;

export type FileEntry = {
	name: string;
	path: string;
	is_dir?: boolean;
	size?: number;
	mtime: string;
};
export type FileListing = {
	path: string;
	parent?: string;
	entries: FileEntry[] | null;
	truncated?: boolean;
};
export type FileHome = {
	dir: string;
	volumes: string[];
	sep: string;
	os: string;
};
export type FileMessage = {
	id?: number;
	op?: string;
	ok?: boolean;
	error?: string;
	detail?: string;
	version?: number;
	transfer?: number;
	path?: string;
	dir?: string;
	rel?: string;
	name?: string;
	size?: number;
	mode?: number;
	mtime?: number | bigint;
	sha256?: string;
	files?: number;
	is_dir?: boolean;
	listing?: FileListing;
	home?: FileHome;
	entry?: FileEntry;
};

export function parseFileJSON(json: string): FileMessage {
	const parsed: unknown = parse(json, undefined, {
		parseNumber(value) {
			const number = Number(value);
			return /^-?\d+$/.test(value) && !Number.isSafeInteger(number)
				? BigInt(value)
				: number;
		},
	});
	if (!parsed || typeof parsed !== "object" || Array.isArray(parsed))
		throw new Error("文件协议消息无效");
	return parsed as FileMessage;
}

export function stringifyFileJSON(msg: FileMessage): string {
	const goEscapes: Record<string, string> = {
		"<": "\\u003c",
		">": "\\u003e",
		"&": "\\u0026",
		"\u2028": "\\u2028",
		"\u2029": "\\u2029",
	};
	return (stringify(msg) ?? "").replace(
		/[<>&\u2028\u2029]/g,
		(char) => goEscapes[char],
	);
}

export type FileFrame = {
	kind: 1 | 2;
	transfer: bigint;
	offset: bigint;
	data: Uint8Array;
};

export function encodeFileFrame(frame: FileFrame): Uint8Array<ArrayBuffer> {
	const bytes = new Uint8Array(17 + frame.data.length);
	bytes[0] = frame.kind;
	view(bytes).setBigUint64(1, frame.transfer);
	view(bytes).setBigInt64(9, frame.offset);
	bytes.set(frame.data, 17);
	return bytes;
}

export function decodeFileFrame(bytes: Uint8Array): FileFrame {
	const kind = bytes[0];
	if (bytes.length < 17 || (kind !== 1 && kind !== 2))
		throw new Error("文件协议帧无效");
	const data = view(bytes);
	return {
		kind,
		transfer: data.getBigUint64(1),
		offset: data.getBigInt64(9),
		data: bytes.subarray(17),
	};
}
