import type { RpcError } from '@protobuf-ts/runtime-rpc';
import { defineStore } from 'pinia';
import { reconnectingServerStream, type ReconnectingStreamState } from '~/composables/grpcws/reconnectingServerStream';
import { createAuthContextRestartHandler, restartForAuthContext as restartAuthContextStream } from '~/utils/authContextStream';
import { getStreamErrorDetails, type StreamErrorDetails } from '~/utils/stream-error';
import { getLivemapLivemapClient } from '~~/gen/ts/clients';
import type { Job } from '~~/gen/ts/resources/jobs/jobs';
import type { Coords } from '~~/gen/ts/resources/livemap/coords';
import type { MarkerMarker } from '~~/gen/ts/resources/livemap/markers/marker_marker';
import type { UserMarker } from '~~/gen/ts/resources/livemap/markers/user_marker';
import type { UserShort } from '~~/gen/ts/resources/users/short/user';
import type {
    JobsList,
    MarkerMarkersUpdates,
    Snapshot,
    StreamResponse,
    UserDeletes,
    UserUpdates,
} from '~~/gen/ts/services/livemap/livemap';

const logger = useLogger('🗺️ Livemap');

// In seconds
const maxBackOffTime = 15;
const initialReconnectBackoffTime = 1.75;
const maxStreamErrorHistory = 15;

export type LivemapStreamError = StreamErrorDetails;

export const useLivemapStore = defineStore(
    'livemap',
    () => {
        const error = ref<RpcError | undefined>(undefined);
        const errorHistory = ref<LivemapStreamError[]>([]);
        const abort = ref<AbortController | undefined>(undefined);
        const stopping = ref<boolean>(false);
        const streamState = ref<ReconnectingStreamState>('idle');
        const reconnectBackoffTime = ref<number>(0);

        const location = ref<Coords | undefined>();
        const showLocationMarker = ref<boolean>(false);
        const markerCoordPickerActive = ref<boolean>(false);
        const markerDragEnabled = ref<boolean>(false);
        const suppressMapPreclickUntil = ref<number>(0);
        const zoom = ref<number>(2);

        const initiated = ref<boolean>(false);
        const userOnDuty = ref<boolean>(false);

        const jobsMarkers = ref<Job[]>([]);
        const jobsUsers = ref<Job[]>([]);

        const markersMarkers = ref<Map<number, MarkerMarker>>(new Map());
        const markersUsers = ref<Map<number, UserMarker>>(new Map());
        const ownMarker = ref<UserMarker | undefined>();

        const selectedMarker = ref<UserMarker | undefined>(undefined);
        const followMarker = ref<boolean>(false);

        const selectMarker = (marker: UserMarker): void => {
            selectedMarker.value = marker;
        };

        const clearSelectedMarker = (): void => {
            if (followMarker.value) return;
            selectedMarker.value = undefined;
        };

        // Marker Management
        /**
         * Remove expired marker markers from the map.
         *
         * This function iterates through all marker markers and removes those that have expired based on their `expiresAt` property.
         */
        const cleanupMarkerMarkers = (): void => {
            const now = new Date();
            markersMarkers.value.forEach((m) => {
                if (!m.expiresAt) return;
                if (toDate(m.expiresAt).getTime() > now.getTime()) return;
                markersMarkers.value.delete(m.id);
            });
        };

        /**
         * Add a new marker to the map or update an existing one.
         * If the marker already exists, its properties will be updated.
         *
         * @param {MarkerMarker} marker - The marker object containing the data to add or update.
         */
        const addOrUpdateMarkerMarker = (marker: MarkerMarker): void => {
            const m = markersMarkers.value.get(marker.id);
            if (!m) {
                markersMarkers.value.set(marker.id, marker);
            } else {
                updateMarkerMarker(m, marker);
            }
        };

        /**
         * Update an existing marker marker with new data.
         *
         * @param {MarkerMarker} dest - The existing marker to be updated.
         * @param {MarkerMarker} src - The new marker data to update the existing marker with.
         */
        const updateMarkerMarker = (dest: MarkerMarker, src: MarkerMarker): void => {
            if (dest.x !== src.x) dest.x = src.x;
            if (dest.y !== src.y) dest.y = src.y;
            if (dest.createdAt !== src.createdAt) dest.createdAt = src.createdAt;
            if (dest.updatedAt !== src.updatedAt) dest.updatedAt = src.updatedAt;
            if (dest.expiresAt !== src.expiresAt) dest.expiresAt = src.expiresAt;
            if (dest.deletedAt !== src.deletedAt) dest.deletedAt = src.deletedAt;
            if (dest.name !== src.name) dest.name = src.name;
            if (dest.description !== src.description) dest.description = src.description;
            if (dest.postal !== src.postal) dest.postal = src.postal;
            if (dest.color !== src.color) dest.color = src.color;
            if (dest.job !== src.job) dest.job = src.job;
            if (dest.jobLabel !== src.jobLabel) dest.jobLabel = src.jobLabel;
            if (dest.public !== src.public) dest.public = src.public;
            if (dest.type !== src.type) dest.type = src.type;
            if (dest.data !== src.data) dest.data = src.data;
            dest.creatorId = src.creatorId;
            if (src.creator !== undefined) {
                if (dest.creator === undefined) {
                    logger.warn('Livemap marker update had no cached creator; replacing it', {
                        markerId: dest.id,
                        creatorId: src.creatorId,
                    });
                    dest.creator = src.creator;
                } else {
                    updateUserInfo(dest.creator, src.creator);
                }
            }
        };

        /**
         * Delete a marker marker by its ID.
         *
         * @param {number} id - The ID of the marker to delete.
         */
        const deleteMarkerMarker = (id: number): void => {
            markersMarkers.value.delete(id);
        };

        // User Marker Management
        /**
         * Add or update a user marker in the map.
         *
         * @param {UserMarker} marker - The user marker object containing the data to add or update.
         */
        const addOrUpdateUserMarker = (marker: UserMarker, activeUserId?: number): UserMarker => {
            const m = markersUsers.value.get(marker.userId);
            let cachedMarker: UserMarker;
            if (!m) {
                markersUsers.value.set(marker.userId, marker);
                cachedMarker = marker;

                // Ensure the job of the user marker is in the users jobs list
                if (!jobsUsers.value.find((j) => j.name === marker.job)) {
                    jobsUsers.value.push({
                        name: marker.job,
                        label: marker.jobLabel,
                        grades: [],
                    });
                }
            } else {
                updateUserMarker(m, marker);
                cachedMarker = m;
            }

            // Update own marker if the active user ID matches the marker's user ID
            if (activeUserId && activeUserId === marker?.userId) {
                ownMarker.value = cachedMarker;
            }

            return cachedMarker;
        };

        /**
         * Update an existing user marker with new data.
         *
         * @param {UserMarker} dest - The existing user marker to be updated.
         * @param {UserMarker} src - The new user marker data to update the existing marker with.
         */
        const updateUserMarker = (dest: UserMarker, src: UserMarker): void => {
            if (dest.x !== src.x) dest.x = src.x;
            if (dest.y !== src.y) dest.y = src.y;
            if (dest.updatedAt !== src.updatedAt) dest.updatedAt = src.updatedAt;
            if (dest.postal !== src.postal) dest.postal = src.postal;
            if (dest.color !== src.color) dest.color = src.color;
            if (dest.job !== src.job) dest.job = src.job;
            if (dest.jobLabel !== src.jobLabel) dest.jobLabel = src.jobLabel;
            if (dest.userId !== src.userId) dest.userId = src.userId;
            if (src.user === undefined) {
                if (dest.user !== undefined) dest.user = undefined;
            } else if (dest.user === undefined) {
                logger.warn('Livemap user marker update had no cached user; replacing it', {
                    userId: src.userId,
                });
                dest.user = src.user;
            } else {
                updateUserInfo(dest.user, src.user);
            }
            if (dest.unitId !== src.unitId) {
                dest.unitId = src.unitId;
                dest.unit = src.unit;
            }
        };

        /**
         * Update user information for a UserShort object.
         *
         * @param {UserShort} dest - The existing user information to be updated.
         * @param {UserShort} src - The new user information to update the existing data with.
         */
        const updateUserInfo = (dest: UserShort, src: UserShort): void => {
            if (dest.firstname !== src.firstname) dest.firstname = src.firstname;
            if (dest.lastname !== src.lastname) dest.lastname = src.lastname;
            if (dest.job !== src.job) dest.job = src.job;
            if (dest.jobLabel !== src.jobLabel) dest.jobLabel = src.jobLabel;
            if (dest.jobGrade !== src.jobGrade) dest.jobGrade = src.jobGrade;
            if (dest.jobGradeLabel !== src.jobGradeLabel) dest.jobGradeLabel = src.jobGradeLabel;
            if (dest.dateofbirth !== src.dateofbirth) dest.dateofbirth = src.dateofbirth;
            if (dest.phoneNumber !== src.phoneNumber) dest.phoneNumber = src.phoneNumber;
            if (dest.profilePicture !== src.profilePicture) dest.profilePicture = src.profilePicture;
        };

        // Stream Management
        /**
         * Handle a single stream response.
         *
         * @param {StreamResponse} resp - The stream response object containing the data to process.
         * @param {number[]} foundMarkers - An array to track found marker IDs.
         * @param {UserLike | null} activeChar - The currently active character, if any.
         */
        const handleStreamResponse = async (
            resp: StreamResponse,
            foundMarkers: number[],
            activeChar: UserLike | null,
        ): Promise<void> => {
            error.value = undefined;
            if (!resp || !resp.data) return;
            if (resp.userOnDuty !== undefined) userOnDuty.value = resp.userOnDuty;
            logger.debug('Received change - oneofKind:', resp.data.oneofKind, resp.data);

            switch (resp.data.oneofKind) {
                case 'jobs':
                    handleJobsUpdate(resp.data.jobs);
                    break;
                case 'markers':
                    handleMarkersUpdate(resp.data.markers, foundMarkers);
                    break;
                case 'snapshot':
                    applyUserSnapshot(resp.data.snapshot, activeChar);
                    break;
                case 'userDeletes':
                    handleUserDeletes(resp.data.userDeletes);
                    break;
                case 'userUpdates':
                    handleUserUpdates(resp.data.userUpdates, activeChar);
                    break;
                default:
                    logger.warn('Unknown data received - oneofKind:' + resp.data.oneofKind);
            }

            if (!userOnDuty.value) {
                if (markersUsers.value.size > 0) {
                    markersUsers.value.clear();
                    logger.info('User is not on duty (anymore), clearing user markers');
                }
            }
        };

        /**
         * Handle jobs update from stream response.
         *
         * @param {JobsList} jobs - The jobs list containing updated job data.
         */
        const handleJobsUpdate = (jobs: JobsList): void => {
            logger.info('Jobs received. Users:', jobs.users.length, 'Markers:', jobs.markers.length);
            jobsMarkers.value = jobs.markers;
            jobsUsers.value = jobs.users;
        };

        /**
         * Handle markers update from stream response.
         *
         * @param {MarkerMarkersUpdates} markers - The markers update data.
         * @param {number[]} foundMarkers - An array to track found marker IDs.
         */
        const handleMarkersUpdate = (markers: MarkerMarkersUpdates, foundMarkers: number[]): void => {
            markers.updated.forEach((v: MarkerMarker) => {
                if (!markers.partial) {
                    foundMarkers.push(v.id);
                }
                addOrUpdateMarkerMarker(v);

                // Ensure the job of the marker marker is in the markers jobs list
                if (v.public !== true && !jobsMarkers.value.find((j) => j.name === v.job)) {
                    jobsMarkers.value.push({
                        name: v.job,
                        label: v.jobLabel,
                        grades: [],
                    });
                }
            });

            markers.deleted.forEach((id: number) => markersMarkers.value.delete(id));
            if (!markers.partial && markers.part <= 0) {
                let removedMarkers = 0;
                markersMarkers.value.forEach((_, id) => {
                    if (!foundMarkers.includes(id)) {
                        markersMarkers.value.delete(id);
                        removedMarkers++;
                    }
                });
                foundMarkers.length = 0;
                logger.debug(`Removed ${removedMarkers} old marker markers`);
            }
        };

        /**
         * Handle snapshot update from stream response.
         *
         * @param {Snapshot} snapshot - The snapshot data containing the current state of markers.
         */
        const applyUserSnapshot = (snapshot: Snapshot, activeChar: UserLike | null): void => {
            markersUsers.value.clear();
            ownMarker.value = undefined;
            snapshot.markers.forEach((marker: UserMarker) => addOrUpdateUserMarker(marker, activeChar?.userId));
            if (selectedMarker.value) {
                const refreshedSelectedMarker = markersUsers.value.get(selectedMarker.value.userId);
                if (refreshedSelectedMarker) {
                    // Snapshot handling replaces the cached marker objects.
                    // Keep tracking attached to the fresh object so its later
                    // position updates continue to drive the map.
                    selectedMarker.value = refreshedSelectedMarker;
                } else {
                    followMarker.value = false;
                    selectedMarker.value = undefined;
                }
            }
            initiated.value = true;
        };

        /**
         * Handle user deletions from stream response.
         *
         * @param {UserDeletes} deletes - The user deletions data.
         */
        const handleUserDeletes = (deletes: UserDeletes): void => {
            for (const userDelete of deletes.deletes) {
                const userId = userDelete.id;
                const um = markersUsers.value.get(userId);
                if (!um || um.job !== userDelete.job) continue;
                markersUsers.value.delete(userId);
                if (selectedMarker.value?.userId === userId) {
                    followMarker.value = false;
                    selectedMarker.value = undefined;
                }
                if (ownMarker.value?.userId === userId) {
                    ownMarker.value = undefined;
                }
                logger.debug('User marker deleted:', userId);
            }
        };

        /**
         * Handle user updates from stream response.
         *
         * @param {UserUpdates} updates - The user updates data.
         * @param {UserLike | null} activeChar - The currently active character, if any.
         */
        const handleUserUpdates = (updates: UserUpdates, activeChar: UserLike | null): void => {
            for (const userUpdate of updates.updates) {
                addOrUpdateUserMarker(userUpdate, activeChar?.userId);
            }
        };

        const toggleFollowMarker = (marker: UserMarker): void => {
            if (followMarker.value && selectedMarker.value?.userId === marker.userId) {
                followMarker.value = false;
                selectedMarker.value = undefined;
                return;
            }

            followMarker.value = true;
            selectedMarker.value = marker;
        };

        const stopFollowingMarker = (): void => {
            followMarker.value = false;
            selectedMarker.value = undefined;
        };

        /**
         * Starts the livemap subscription and processes its updates.
         */
        const startStream = async (): Promise<void> => {
            if (abort.value !== undefined) return;

            stopping.value = false;
            logger.debug('Starting Stream');

            const { activeChar } = useAuth();

            // Reserve the stream slot before awaiting client creation so concurrent
            // callers cannot start duplicate streams.
            const streamAbort = new AbortController();
            abort.value = streamAbort;
            error.value = undefined;
            streamState.value = 'connecting';

            const foundMarkers: number[] = [];
            cleanupMarkerMarkers();

            try {
                const livemapLivemapClient = await getLivemapLivemapClient();
                if (abort.value !== streamAbort || streamAbort.signal.aborted) return;

                for await (const respRaw of reconnectingServerStream({
                    signal: streamAbort.signal,
                    initialDelayMs: initialReconnectBackoffTime * 1000,
                    maxDelayMs: maxBackOffTime * 1000,
                    create: (signal) => livemapLivemapClient.stream({}, { abort: signal }),
                    onState: (state) => {
                        streamState.value = state;
                    },
                    onReady: () => {
                        reconnectBackoffTime.value = 0;
                        logger.debug('Livemap stream is ready');
                    },
                    onRetry: (streamError, delayMs) => {
                        reconnectBackoffTime.value = delayMs / 1000;
                        if (streamError !== undefined) {
                            errorHistory.value = [...errorHistory.value, getStreamErrorDetails(streamError)].slice(
                                -maxStreamErrorHistory,
                            );
                        }
                        logger.debug('Livemap stream reconnect scheduled', streamError, delayMs);
                    },
                })) {
                    const resp = respRaw as StreamResponse;
                    await handleStreamResponse(resp, foundMarkers, activeChar.value);
                }
            } catch (e) {
                const err = e as RpcError;
                error.value = undefined;
                if (err.code === 'CANCELLED' || err.code === 'ABORTED') {
                    if (abort.value === streamAbort && !streamAbort.signal.aborted) {
                        await restartStream();
                    }
                    return;
                }
                logger.error('Stream failed', err.code, err.message, err.cause);
                errorHistory.value = [...errorHistory.value, getStreamErrorDetails(e)].slice(-maxStreamErrorHistory);
                streamState.value = 'error';
                if (abort.value === streamAbort && !streamAbort.signal.aborted) {
                    await restartStream();
                } else {
                    error.value = err;
                }
            }
            logger.debug('Stream ended');
        };

        /**
         * Stops the livemap subscription; `end` marks a permanent lifecycle stop.
         *
         * @param {boolean} [end] - Whether to mark the stream as stopping.
         */
        const stopStream = async (end?: boolean): Promise<void> => {
            if (end === true) stopping.value = true;
            streamState.value = end === true ? 'stopped' : 'reconnecting';
            if (abort.value) {
                abort.value.abort();
                logger.debug('Stopping Stream');
            }
            abort.value = undefined;
        };

        /**
         * Restarts after a non-wrapper failure or an explicit caller request.
         */
        const restartStream = async (): Promise<void> => {
            if (!abort.value || abort.value.signal.aborted) return;
            if (reconnectBackoffTime.value > maxBackOffTime) {
                reconnectBackoffTime.value = initialReconnectBackoffTime;
            } else {
                reconnectBackoffTime.value += initialReconnectBackoffTime;
            }
            logger.debug('Restart back off time in', reconnectBackoffTime.value, 'seconds');
            await stopStream();
            useTimeoutFn(async () => {
                if (!stopping.value) {
                    startStream();
                }
            }, reconnectBackoffTime.value * 1000);
        };

        /**
         * Restart immediately after the committed auth context changes.
         * Unlike reconnects caused by transport failures, an auth change does
         * not need exponential backoff: the old stream must stop serving its
         * former authorization context as soon as possible.
         */
        const restartForAuthContext = async (): Promise<void> => {
            // The stream may have supplied jobs and markers which are no
            // longer authorized in the new work context. Clear them before
            // reconnecting so the old projection is never rendered while the
            // new stream is authorizing and loading its snapshot.
            const settingsStore = useSettingsStore();
            jobsMarkers.value.forEach((job) => settingsStore.removeLivemapLayer(`markers_${job.name}`));
            jobsUsers.value.forEach((job) => settingsStore.removeLivemapLayer(`users_${job.name}`));
            jobsMarkers.value = [];
            jobsUsers.value = [];
            markersMarkers.value.clear();
            markersUsers.value.clear();
            ownMarker.value = undefined;
            selectedMarker.value = undefined;
            followMarker.value = false;
            initiated.value = false;
            userOnDuty.value = false;

            await restartAuthContextStream({ abort: abort.value, isStopping: () => stopping.value }, stopStream, startStream);
        };

        const auth = useAuth();
        watch(
            [() => auth.keys.userState.value, () => auth.isQueryTransitioning.value],
            createAuthContextRestartHandler(auth.keys.userState.value, () => void restartForAuthContext()),
            { flush: 'sync' },
        );

        // Misc Actions
        /**
         * Move to the given coordinates and optionally set an in-game waypoint.
         *
         * @param {Coords} loc - The coordinates to move to.
         * @param {boolean} [ingame=true] - Whether to set an in-game waypoint.
         */
        const gotoCoords = async (loc: Coords, ingame: boolean = true): Promise<void> => {
            location.value = { x: loc.x, y: loc.y };
            if (ingame) return await setWaypoint(loc.x, loc.y);
        };

        const suppressMapPreclick = (durationMs: number = 500): void => {
            suppressMapPreclickUntil.value = Date.now() + durationMs;
        };

        return {
            error,
            errorHistory,
            abort,
            stopping,
            streamState,
            reconnectBackoffTime,
            location,
            showLocationMarker,
            markerCoordPickerActive,
            markerDragEnabled,
            suppressMapPreclickUntil,
            zoom,
            initiated,
            userOnDuty,
            jobsMarkers,
            jobsUsers,
            markersMarkers,
            markersUsers,
            ownMarker,
            selectedMarker,
            followMarker,
            selectMarker,
            clearSelectedMarker,
            toggleFollowMarker,
            stopFollowingMarker,
            applyUserSnapshot,

            startStream,
            stopStream,
            restartStream,
            restartForAuthContext,
            addOrUpdateMarkerMarker,
            addOrUpdateUserMarker,
            updateUserMarker,
            updateUserInfo,
            deleteMarkerMarker,
            gotoCoords,
            suppressMapPreclick,
        };
    },
    {
        persist: false,
    },
);

if (import.meta.hot) {
    import.meta.hot.accept(acceptHMRUpdate(useLivemapStore, import.meta.hot));
}
