import { deviceCode, publicKey, toBase64 } from "./protocol/auth";

type Recent = { code: string; time: number };
type BrowserData = {
	seed: Uint8Array;
	recent: Recent[];
	addresses: Record<string, string>;
	webToken: string;
};

function newIdentity(): BrowserData {
	return {
		seed: crypto.getRandomValues(new Uint8Array(32)),
		recent: [],
		addresses: {},
		webToken: "",
	};
}

function openDB(): Promise<IDBDatabase> {
	return new Promise((resolve, reject) => {
		const request = indexedDB.open("kkdesk-web", 1);
		request.onupgradeneeded = () => request.result.createObjectStore("browser");
		request.onsuccess = () => resolve(request.result);
		request.onerror = () => reject(request.error);
	});
}

export class BrowserStore {
	private constructor(
		private db: IDBDatabase,
		private data: BrowserData,
	) {}

	static async open() {
		const db = await openDB();
		const initial = newIdentity();
		const store = new BrowserStore(db, initial);
		await store.update((data) => data);
		return store;
	}

	private update(change: (data: BrowserData) => BrowserData) {
		return new Promise<void>((resolve, reject) => {
			const transaction = this.db.transaction("browser", "readwrite");
			const store = transaction.objectStore("browser");
			const request = store.get("state");
			let next: BrowserData;
			let failure: unknown;
			request.onsuccess = () => {
				try {
					next = change(request.result ?? this.data);
					store.put(next, "state");
				} catch (error) {
					failure = error;
					transaction.abort();
				}
			};
			transaction.oncomplete = () => {
				this.data = next;
				resolve();
			};
			transaction.onabort = () => reject(failure ?? transaction.error);
		});
	}

	get seed() {
		return this.data.seed;
	}
	get recent() {
		return this.data.recent;
	}
	get webToken() {
		return this.data.webToken;
	}
	get code() {
		return deviceCode(toBase64(publicKey(this.seed)));
	}

	async check(address: string, key: string) {
		let known = false;
		await this.update((data) => {
			const existing = data.addresses[address];
			if (existing && existing !== key)
				throw new Error(
					"这台电脑的身份已改变。确认对方身份后可清除本浏览器记录再连接。",
				);
			known = Boolean(existing);
			return data;
		});
		return known;
	}

	remember(address: string, key: string) {
		return this.update((data) => {
			const existing = data.addresses[address];
			if (existing && existing !== key)
				throw new Error("这台电脑的身份已改变，已断开");
			return { ...data, addresses: { ...data.addresses, [address]: key } };
		});
	}

	connected(code: string, webToken: string) {
		return this.update((data) => ({
			...data,
			webToken,
			recent: [
				{ code, time: Date.now() },
				...data.recent.filter((entry) => entry.code !== code),
			].slice(0, 6),
		}));
	}

	clear() {
		return this.update(() => newIdentity());
	}
}
