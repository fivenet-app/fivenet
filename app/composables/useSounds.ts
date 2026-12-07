import type { HowlOptions, Howl as HowlType } from 'howler';
import { storeToRefs } from 'pinia';
import { unref, type MaybeRef } from 'vue';
import { useSettingsStore } from '~/stores/settings';

export type SoundKeys =
    | 'notification'
    // Centrum Sounds
    | 'dispatch.attention'
    | 'dispatch.dispatchSOS'
    | 'dispatch.dispatchAssigned'
    | 'dispatch.dispatchCompleted';

export type NotificationSound = {
    value: 'default' | 'custom' | 'none';
    custom?: string;
};

type StoredSound = {
    blob: Blob;
    filename?: string;
    ext?: string;
};

export type CustomSound = {
    id: string;
    filename: string;
    ext?: string;
};

type StoredCustomSound = CustomSound & {
    blob: Blob;
};

// Built-in sounds are static assets. Keep this registry separate from custom sounds so a future dynamic sound API can
// provide remote sources and cache metadata without changing the playback API.
const SoundsRegister: Record<SoundKeys, string> = {
    notification: '/sounds/notification.aac',
    'dispatch.attention': '/sounds/dispatch/attention.aac',
    'dispatch.dispatchSOS': '/sounds/dispatch/dispatch_sos.aac',
    'dispatch.dispatchAssigned': '/sounds/dispatch/dispatch_assigned.aac',
    'dispatch.dispatchCompleted': '/sounds/dispatch/dispatch_completed.aac',
} as const;

const DB_NAME = 'fivenet-sounds';
const STORE_NAME = 'fivenet_sounds_v0';
const CUSTOM_SOUNDS_STORE_NAME = 'fivenet_custom_sounds_v1';
export const MAX_CUSTOM_SOUNDS = 10;

const disabledSound: NotificationSound = { value: 'none' } as const;

type CachedSound = {
    howl: HowlType;
    cacheKey: string;
    objectUrl?: string;
    format?: string | string[];
};

const soundCache = new Map<SoundKeys, CachedSound>();
const loadInFlight = new Map<SoundKeys, Promise<CachedSound | undefined>>();

let dbPromise: Promise<IDBDatabase> | undefined;
let howlerPromise: Promise<typeof import('howler')> | undefined;

function getDB(): Promise<IDBDatabase> {
    if (!dbPromise) {
        dbPromise = new Promise((resolve, reject) => {
            const req = indexedDB.open(DB_NAME, 2);

            req.onupgradeneeded = () => {
                const db = req.result;
                if (!db.objectStoreNames.contains(STORE_NAME)) {
                    db.createObjectStore(STORE_NAME);
                }
                if (!db.objectStoreNames.contains(CUSTOM_SOUNDS_STORE_NAME)) {
                    db.createObjectStore(CUSTOM_SOUNDS_STORE_NAME, { keyPath: 'id' });
                }
            };

            req.onsuccess = () => {
                const db = req.result;
                db.onversionchange = () => {
                    db.close();
                    dbPromise = undefined;
                };
                resolve(db);
            };
            req.onerror = () => reject(req.error ?? new Error('Failed to open IndexedDB'));
            req.onblocked = () => reject(new Error('Sound storage is blocked by another open FiveNet tab'));
        });
    }

    return dbPromise;
}

export async function putCustomSound(file: File): Promise<CustomSound> {
    const db = await getDB();
    const count = await requestResult<number>(txStore(db, CUSTOM_SOUNDS_STORE_NAME, 'readonly').count());

    if (count >= MAX_CUSTOM_SOUNDS) {
        throw new Error(`A maximum of ${MAX_CUSTOM_SOUNDS} custom sounds can be stored`);
    }

    const sound: CustomSound = {
        id: createSoundId(),
        filename: file.name,
        ext: deriveExtension(file.name, file.type),
    };
    const record: StoredCustomSound = { ...sound, blob: file };
    const transaction = db.transaction([CUSTOM_SOUNDS_STORE_NAME], 'readwrite');
    transaction.objectStore(CUSTOM_SOUNDS_STORE_NAME).put(record);
    await transactionDone(transaction);
    return sound;
}

export async function getCustomSounds(): Promise<CustomSound[]> {
    const db = await getDB();
    const transaction = db.transaction([CUSTOM_SOUNDS_STORE_NAME], 'readonly');
    const sounds = await requestResult<StoredCustomSound[]>(transaction.objectStore(CUSTOM_SOUNDS_STORE_NAME).getAll());
    return sounds.map(({ id, filename, ext }) => ({ id, filename, ext }));
}

export async function deleteCustomSound(id: string): Promise<void> {
    const db = await getDB();
    const transaction = db.transaction([CUSTOM_SOUNDS_STORE_NAME], 'readwrite');
    transaction.objectStore(CUSTOM_SOUNDS_STORE_NAME).delete(id);
    await transactionDone(transaction);

    for (const [key, cached] of soundCache) {
        if (cached.cacheKey === `custom:${id}`) {
            cached.howl.unload();
            if (cached.objectUrl) URL.revokeObjectURL(cached.objectUrl);
            soundCache.delete(key);
        }
    }
}

/**
 * Checks whether the browser can decode a custom sound before saving it. Playback is muted and stopped immediately.
 */
export function validateCustomSound(file: Blob): Promise<void> {
    return new Promise((resolve, reject) => {
        const objectUrl = URL.createObjectURL(file);
        const audio = new Audio();

        const cleanup = () => {
            clearTimeout(timeout);
            audio.oncanplay = null;
            audio.onerror = null;
            audio.pause();
            audio.removeAttribute('src');
            audio.load();
            URL.revokeObjectURL(objectUrl);
        };
        const fail = (message: string) => {
            cleanup();
            reject(new Error(message));
        };

        audio.preload = 'auto';
        audio.muted = true;
        audio.volume = 0;
        audio.oncanplay = () => {
            audio.play().then(
                () => {
                    cleanup();
                    resolve();
                },
                () => fail('The selected sound could not be played'),
            );
        };
        audio.onerror = () => fail('The selected file is not a supported audio format');
        const timeout = setTimeout(() => fail('The selected sound took too long to load'), 10000);
        audio.src = objectUrl;
        audio.load();
    });
}

export type UseSoundsOptions = Omit<HowlOptions, 'src' | 'volume' | 'onload'> & {
    volume?: MaybeRef<number>;
    /**
     * Alias for Howler `rate` for compatibility with @vueuse/sound API
     */
    playbackRate?: number;
    onload?: () => void;
};

export type UseSoundsReturn = {
    play: () => void;
    stop: () => void;
};

type ResolvedSource = { src: string; cacheKey: string; objectUrl?: string; format?: string | string[]; html5?: boolean };

async function resolveSoundSource(name: SoundKeys, sound: NotificationSound): Promise<ResolvedSource> {
    if (sound.value !== 'custom') {
        return { src: SoundsRegister[name], cacheKey: `default:${name}` };
    }

    try {
        const db = await getDB();
        const customStore = txStore(db, CUSTOM_SOUNDS_STORE_NAME, 'readonly');
        const customSound = sound.custom
            ? await requestResult<StoredCustomSound | undefined>(customStore.get(sound.custom))
            : undefined;
        const legacyStore = txStore(db, STORE_NAME, 'readonly');
        const legacySound = customSound
            ? undefined
            : await requestResult<Blob | StoredSound | undefined>(legacyStore.get(name));
        const blob = customSound?.blob ?? (legacySound instanceof Blob ? legacySound : legacySound?.blob);
        const ext = customSound?.ext ?? (legacySound instanceof Blob ? undefined : legacySound?.ext);

        if (blob) {
            const objectUrl = URL.createObjectURL(blob);
            return {
                src: objectUrl,
                cacheKey: customSound ? `custom:${customSound.id}` : `legacy:${name}`,
                objectUrl,
                format: ext ? [ext] : undefined,
                // Chromium 106's NUI can fail to XHR blob URLs for Web Audio. Native audio handles them directly.
                html5: true,
            };
        }
    } catch (e) {
        console.warn('Falling back to default sound after IndexedDB failure', e);
    }

    return { src: SoundsRegister[name], cacheKey: `default:${name}` };
}

function mergeStructuralOptions(options?: UseSoundsOptions): Partial<HowlOptions> {
    if (!options) return {};

    const { sprite, format, html5, xhr } = options;
    return { sprite, format, html5, xhr };
}

async function getHowler(): Promise<typeof import('howler')> {
    if (!howlerPromise) howlerPromise = import('howler');

    return howlerPromise;
}

async function ensureHowl(
    name: SoundKeys,
    sound: NotificationSound,
    structuralOptions?: Partial<HowlOptions>,
): Promise<CachedSound | undefined> {
    if (sound.value === 'none') return undefined;

    const cached = soundCache.get(name);
    const inFlight = loadInFlight.get(name);
    if (inFlight) return inFlight;

    const loadPromise = (async () => {
        const { src, cacheKey, objectUrl, format, html5 } = await resolveSoundSource(name, sound);

        if (cached && cached.cacheKey === cacheKey) {
            if (objectUrl) URL.revokeObjectURL(objectUrl);
            loadInFlight.delete(name);
            return cached;
        }

        if (cached) {
            cached.howl.unload();
            if (cached.objectUrl) URL.revokeObjectURL(cached.objectUrl);
        }

        const { Howl } = await getHowler();

        const howl = new Howl({
            src: [src],
            preload: true,
            format: structuralOptions?.format ?? format,
            html5: structuralOptions?.html5 ?? html5,
            ...structuralOptions,
        });

        const newCached: CachedSound = { howl, cacheKey, objectUrl, format: structuralOptions?.format ?? format };
        soundCache.set(name, newCached);
        loadInFlight.delete(name);
        return newCached;
    })().catch((e) => {
        console.warn(`Failed to load sound ${name}`, e);
        loadInFlight.delete(name);
        return undefined;
    });

    loadInFlight.set(name, loadPromise);
    return loadPromise;
}

function txStore(db: IDBDatabase, name: string, mode: IDBTransactionMode): IDBObjectStore {
    return db.transaction([name], mode).objectStore(name);
}

function requestResult<T>(request: IDBRequest<T>): Promise<T> {
    return new Promise((resolve, reject) => {
        request.onsuccess = () => resolve(request.result);
        request.onerror = () => reject(request.error ?? new Error('IndexedDB request failed'));
    });
}

function transactionDone(transaction: IDBTransaction): Promise<void> {
    return new Promise((resolve, reject) => {
        transaction.oncomplete = () => resolve();
        transaction.onerror = () => reject(transaction.error ?? new Error('IndexedDB transaction failed'));
        transaction.onabort = () => reject(transaction.error ?? new Error('IndexedDB transaction was aborted'));
    });
}

function createSoundId(): string {
    if (typeof crypto !== 'undefined' && 'randomUUID' in crypto) return crypto.randomUUID();
    return `sound-${Date.now()}-${Math.random().toString(36).slice(2)}`;
}

export function useSounds(name: SoundKeys, options?: UseSoundsOptions): UseSoundsReturn {
    const settingsStore = useSettingsStore();
    const { audio } = storeToRefs(settingsStore);

    const structuralOptions = mergeStructuralOptions(options);

    const play = () => {
        const soundSetting = audio.value.sounds[name] ?? disabledSound;
        ensureHowl(name, soundSetting, structuralOptions).then((cached) => {
            if (!cached) return;

            const volume = clamp(unref(options?.volume ?? audio.value.notificationsVolume) ?? 1, 0, 1);
            const rate = options?.rate ?? options?.playbackRate;

            if (options?.onload) {
                if (cached.howl.state() === 'loaded') {
                    options.onload();
                } else {
                    cached.howl.once('load', options.onload);
                }
            }

            const id = cached.howl.play();

            if (rate !== undefined) cached.howl.rate(rate, id);
            if (options?.loop !== undefined) cached.howl.loop(options.loop, id);
            cached.howl.volume(volume, id);
        });
    };

    const stop = () => {
        const soundSetting = audio.value.sounds[name] ?? disabledSound;
        ensureHowl(name, soundSetting, structuralOptions).then((cached) => {
            cached?.howl.stop();
        });
    };

    return { play, stop };
}

function clamp(value: number, min: number, max: number): number {
    return Math.min(Math.max(value, min), max);
}

function deriveExtension(filename?: string, mimeType?: string): string | undefined {
    if (filename) {
        const lastDot = filename.lastIndexOf('.');
        if (lastDot > -1 && lastDot < filename.length - 1) {
            return filename.slice(lastDot + 1).toLowerCase();
        }
    }

    if (!mimeType) return undefined;

    if (mimeType === 'audio/mpeg') return 'mp3';
    if (mimeType === 'audio/ogg') return 'ogg';
    if (mimeType === 'audio/wav' || mimeType === 'audio/x-wav') return 'wav';
    if (mimeType === 'audio/aac') return 'aac';

    return undefined;
}
