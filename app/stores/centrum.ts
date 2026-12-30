import type { RpcError } from '@protobuf-ts/runtime-rpc';
import { defineStore } from 'pinia';
import { compareUnitsBySortOrder } from '~/components/dispatch/helpers';
import { type ReconnectingStreamState, reconnectingServerStream } from '~/composables/grpcws/reconnectingServerStream';
import type { NotificationActionI18n } from '~/types/notifications';
import { createAuthContextRestartHandler, restartForAuthContext as restartAuthContextStream } from '~/utils/authContextStream';
import { type StreamErrorDetails, getStreamErrorDetails } from '~/utils/stream-error';
import { getCentrumCentrumClient, getCentrumDispatchesClient } from '~~/gen/ts/clients';
import type { Dispatchers } from '~~/gen/ts/resources/centrum/dispatchers/dispatchers';
import {
    type Dispatch,
    type DispatchStatus,
    StatusDispatch,
    TakeDispatchResp,
} from '~~/gen/ts/resources/centrum/dispatches/dispatches';
import { type EffectiveAccess, type Settings, CentrumMode, CentrumType } from '~~/gen/ts/resources/centrum/settings/settings';
import {
    type Unit,
    type UnitAssignments,
    type UnitSpec,
    type UnitStatus,
    StatusUnit,
} from '~~/gen/ts/resources/centrum/units/units';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';
import type { Timestamp } from '~~/gen/ts/resources/timestamp/timestamp';
import type { StreamResponse } from '~~/gen/ts/services/centrum/centrum';

const logger = useLogger('⛑️ Centrum');

const cleanupInterval = 40 * 1000; // 40 seconds
const dispatchEndOfLifeTime = 2 * 60 * 60 * 1000; // 2 hours
const maxFeedItems = 100;
const revisionTombstoneLifetime = 5 * 60 * 1000; // 5 minutes
const maxRevisionTombstones = 1_000;

// In seconds
const maxBackOffTime = 7;
const initialReconnectBackoffTime = 0.75;
const maxStreamErrorHistory = 15;

export type canDoAction = 'TakeControl' | 'TakeDispatch' | 'AssignDispatch' | 'UpdateDispatchStatus' | 'UpdateUnitStatus';

type CentrumDemoSnapshot = {
    settings: Settings | undefined;
    acls: EffectiveAccess | undefined;
    dispatchers: Dispatchers[];
    feed: (DispatchStatus | UnitStatus)[];
    isDispatcher: boolean;
    isCenter: boolean;
    units: Map<number, Unit>;
    dispatches: Map<number, Dispatch>;
    ownUnitId: number | undefined;
    ownDispatches: number[];
    pendingDispatches: number[];
};

type ProjectionRevision = {
    revision: number;
    deletedAt?: number;
};

type UnitComponent = 'spec' | 'members' | 'status';
type DispatchComponent = 'spec' | 'assignments' | 'status';

export const replaceUnitMembersWithTransition = (
    existing: Unit,
    incoming: UnitAssignments,
    activeUserId: number | undefined,
): { wasOwnUnit: boolean; isOwnUnit: boolean } => {
    const wasOwnUnit = existing.users.some((user) => user.userId === activeUserId);
    existing.users.length = 0;
    if (incoming.users.length > 0) {
        existing.users.push(...incoming.users);
    }
    return {
        wasOwnUnit,
        isOwnUnit: existing.users.some((user) => user.userId === activeUserId),
    };
};

export const useCentrumStore = defineStore(
    'centrum',
    () => {
        const notifications = useNotificationsStore();

        const error = ref<RpcError | undefined>(undefined);
        const errorHistory = ref<StreamErrorDetails[]>([]);
        const abort = ref<AbortController | undefined>(undefined);
        const cleanupIntervalId = ref<ReturnType<typeof setInterval> | undefined>(undefined);
        const stopping = ref<boolean>(false);
        const streamState = ref<ReconnectingStreamState>('idle');
        const reconnectBackoffTime = ref<number>(initialReconnectBackoffTime);

        const timeCorrection = ref<number>(0);

        const acls = ref<EffectiveAccess | undefined>(undefined);
        const settings = ref<Settings | undefined>(undefined);
        const isDispatcher = ref<boolean>(false);
        const dispatchers = ref<Dispatchers[]>([]);
        const feed = ref<(DispatchStatus | UnitStatus)[]>([]);
        const isCenter = ref<boolean>(false);

        const units = ref<Map<number, Unit>>(new Map());
        const dispatches = ref<Map<number, Dispatch>>(new Map());
        // KV stream revisions order aggregate updates and bounded delete tombstones.
        const unitRevisions = new Map<number, ProjectionRevision>();
        const unitComponentRevisions = new Map<number, Map<UnitComponent, ProjectionRevision>>();
        const dispatchRevisions = new Map<number, ProjectionRevision>();
        const dispatchComponentRevisions = new Map<number, Map<DispatchComponent, ProjectionRevision>>();

        const ownUnitId = ref<number | undefined>(undefined);
        const ownDispatches = ref<number[]>([]);
        const pendingDispatches = ref<number[]>([]);
        const pendingDispatchExpiryTimers = new Map<number, ReturnType<typeof setTimeout>>();
        const isDemo = ref(false);
        let demoSnapshot: CentrumDemoSnapshot | undefined;

        const demoUnitId = -910001;
        const demoSecondUnitId = -910002;
        const demoDispatchId = -920001;
        const demoAssignedDispatchId = -920002;

        const demoTimestamp = (): Timestamp => ({
            timestamp: {
                seconds: Math.floor(Date.now() / 1000),
                nanos: 0,
            },
        });

        const dispatchSOS = useSounds('dispatch.dispatchSOS');
        const dispatchAssigned = useSounds('dispatch.dispatchAssigned');
        const dispatchCompleted = useSounds('dispatch.dispatchCompleted');

        // Helpers
        /**
         * Removes a dispatch from the user's own dispatches.
         * @param {number} id - The ID of the dispatch to remove.
         */
        const removeOwnDispatch = (id: number): void => {
            const idx = ownDispatches.value.findIndex((d) => d === id);
            if (idx > -1) {
                ownDispatches.value.splice(idx, 1);
            }
        };

        const clearPendingDispatchExpiry = (id: number): void => {
            const timer = pendingDispatchExpiryTimers.get(id);
            if (timer) {
                clearTimeout(timer);
                pendingDispatchExpiryTimers.delete(id);
            }
        };

        const clearPendingDispatchExpiries = (): void => {
            pendingDispatchExpiryTimers.forEach((timer) => clearTimeout(timer));
            pendingDispatchExpiryTimers.clear();
        };

        const pruneRevisionTombstones = (revisions: Map<number, ProjectionRevision>): void => {
            const now = Date.now();
            const tombstones: [number, ProjectionRevision][] = [];

            for (const [id, revision] of revisions) {
                if (revision.deletedAt === undefined) continue;
                if (now - revision.deletedAt >= revisionTombstoneLifetime) {
                    revisions.delete(id);
                    continue;
                }
                tombstones.push([id, revision]);
            }

            tombstones.sort(([, a], [, b]) => a.deletedAt! - b.deletedAt!);
            for (const [id] of tombstones.slice(0, Math.max(0, tombstones.length - maxRevisionTombstones))) {
                revisions.delete(id);
            }
        };

        const pruneComponentRevisionTombstones = <T extends string>(
            revisionsByResource: Map<number, Map<T, ProjectionRevision>>,
        ): void => {
            const now = Date.now();
            const tombstones: [number, T, ProjectionRevision][] = [];
            for (const [id, revisions] of revisionsByResource) {
                for (const [component, revision] of revisions) {
                    if (revision.deletedAt === undefined) continue;
                    if (now - revision.deletedAt >= revisionTombstoneLifetime) {
                        revisions.delete(component);
                        continue;
                    }
                    tombstones.push([id, component, revision]);
                }
                if (revisions.size === 0) revisionsByResource.delete(id);
            }
            tombstones.sort(([, , a], [, , b]) => a.deletedAt! - b.deletedAt!);
            for (const [id, component] of tombstones.slice(0, Math.max(0, tombstones.length - maxRevisionTombstones))) {
                revisionsByResource.get(id)?.delete(component);
            }
        };

        /**
         * Removes a dispatch from the pending dispatches.
         * @param {number} id - The ID of the dispatch to remove.
         */
        const removePendingDispatch = (id: number): void => {
            clearPendingDispatchExpiry(id);
            const idx = pendingDispatches.value.findIndex((d) => d === id);
            if (idx > -1) {
                pendingDispatches.value.splice(idx, 1);
            }
        };

        const schedulePendingDispatchExpiry = (id: number, expiresAt: Timestamp): void => {
            clearPendingDispatchExpiry(id);

            const expire = (): void => {
                pendingDispatchExpiryTimers.delete(id);
                const assignment = dispatches.value.get(id)?.units.find((ua) => ua.unitId === ownUnitId.value);
                if (!assignment?.expiresAt) return;

                const remaining = toDate(assignment.expiresAt).getTime() - (Date.now() - timeCorrection.value);
                if (remaining > 0) {
                    schedulePendingDispatchExpiry(id, assignment.expiresAt);
                    return;
                }

                removePendingDispatch(id);
            };

            const remaining = toDate(expiresAt).getTime() - (Date.now() - timeCorrection.value);
            if (remaining <= 0) {
                expire();
                return;
            }

            pendingDispatchExpiryTimers.set(id, setTimeout(expire, remaining));
        };

        const isTransientDispatchUnitStatus = (status?: StatusDispatch): boolean => {
            return status === StatusDispatch.UNIT_ASSIGNED || status === StatusDispatch.UNIT_UNASSIGNED;
        };

        const isOperationalDispatchStatus = (status?: StatusDispatch): boolean =>
            status === StatusDispatch.EN_ROUTE ||
            status === StatusDispatch.ON_SCENE ||
            status === StatusDispatch.NEED_ASSISTANCE;

        const normalizeUnit = (unit: Unit): Unit => {
            if (!unit.access) {
                unit.access = {
                    jobs: [],
                    users: [],
                    qualifications: [],
                };
            }
            if (!unit.status) {
                unit.status = {
                    unitId: unit.id,
                    id: 0,
                    status: StatusUnit.UNKNOWN,
                };
            }

            return unit;
        };

        const normalizeDispatch = (dispatchObj: Dispatch): Dispatch => {
            if (!dispatchObj.status) {
                dispatchObj.status = {
                    dispatchId: dispatchObj.id,
                    id: 0,
                    status: StatusDispatch.NEW,
                };
            }

            return dispatchObj;
        };

        /**
         * Gets the current mode of the centrum.
         * @returns {CentrumMode} The current mode of the centrum.
         */
        const getCurrentMode = computed<CentrumMode>(() => {
            return dispatchers.value.some((dispatchers) => dispatchers.dispatchers.length > 0)
                ? (settings.value?.mode ?? CentrumMode.UNSPECIFIED)
                : (settings.value?.fallbackMode ?? CentrumMode.UNSPECIFIED);
        });

        /**
         * Gets the dispatchers for the current job.
         * @returns {Dispatchers | undefined} The dispatchers for the current job, or undefined if none exist.
         */
        const getJobDispatchers = computed((): Dispatchers | undefined => {
            const { activeChar } = useAuth();
            return dispatchers.value.find((d) => d.job === activeChar.value?.job);
        });

        /**
         * Checks if any dispatchers are active.
         * @returns {boolean} True if any dispatchers are active, false otherwise.
         */
        const anyDispatchersActive = computed(() => {
            return (
                dispatchers.value !== undefined &&
                dispatchers.value.length > 0 &&
                dispatchers.value.map((d) => d.dispatchers.length).reduce((sum, d) => d + sum) > 0
            );
        });

        /**
         * Gets the user's own unit.
         * @returns {Unit | undefined} The user's own unit, or undefined if none exists.
         */
        const getOwnUnit = computed<Unit | undefined>(() => {
            return ownUnitId.value !== undefined ? units.value.get(ownUnitId.value) : undefined;
        });

        /**
         * Gets the sorted list of units for the current job.
         * @returns {Unit[]} The sorted list of units.
         */
        const getSortedUnits = computed<Unit[]>(() => {
            const { activeChar } = useAuth();

            return Array.from(units.value.values())
                .filter((u) => u.job === activeChar.value?.job)
                .sort(compareUnitsBySortOrder);
        });

        /**
         * Gets the sorted list of dispatches.
         * @returns {Dispatch[]} The sorted list of dispatches.
         */
        const getSortedDispatches = computed<Dispatch[]>(() => {
            return Array.from(dispatches.value, ([_, dsp]) => dsp).sort((a, b) => a.id - b.id);
        });

        /**
         * Gets the sorted list of the user's own dispatches.
         * @returns {number[]} The sorted list of the user's own dispatches in descending order.
         */
        const getSortedOwnDispatches = computed<number[]>(() => {
            // Sort descending
            return [...ownDispatches.value].sort((a, b) => b - a);
        });

        /**
         * Checks if the centrum supports multiple jobs.
         * @returns {boolean} True if multiple jobs are supported, false otherwise.
         */
        const isMultiJob = computed((): boolean => {
            return (
                settings.value?.effectiveAccess?.dispatches?.jobs !== undefined &&
                settings.value.effectiveAccess.dispatches.jobs.length > 0
            );
        });

        /**
         * Sets or updates the centrum settings.
         * @param {Settings} newSettings - The new settings to apply.
         */
        const setOrUpdateSettings = (newSettings: Settings): void => {
            const { activeChar } = useAuth();
            if (newSettings.job !== activeChar.value?.job) return;

            if (settings.value !== undefined) {
                settings.value.enabled = newSettings.enabled;
                settings.value.job = newSettings.job;
                settings.value.mode = newSettings.mode;
                settings.value.fallbackMode = newSettings.fallbackMode;
                settings.value.timings = newSettings.timings;
            } else {
                settings.value = newSettings;
            }
        };

        // Units
        /**
         * Applies the configured portion of a unit. Component events can use
         * this without touching live status or membership state.
         */
        const updateUnitSpec = (existing: Unit, incoming: Unit | UnitSpec): void => {
            existing.job = incoming.job;
            existing.createdAt = incoming.createdAt;
            existing.updatedAt = incoming.updatedAt;
            existing.name = incoming.name;
            existing.sortOrder = incoming.sortOrder;
            existing.initials = incoming.initials;
            existing.color = incoming.color;
            existing.icon = incoming.icon;
            existing.description = incoming.description;
            existing.jobLabel = incoming.jobLabel;
            existing.attributes = incoming.attributes;
            existing.homePostal = incoming.homePostal;
            existing.access = incoming.access;
        };

        const ensureUnitProjection = (id: number, job = ''): Unit => {
            let unit = units.value.get(id);
            if (!unit) {
                unit = normalizeUnit({
                    id,
                    job,
                    sortOrder: 0,
                    name: '',
                    initials: '',
                    color: '',
                    users: [],
                } as Unit);
                units.value.set(id, unit);
            }
            return unit;
        };

        /**
         * Replaces membership as a snapshot. Never merge/append repeated
         * assignments: the KV component owns the complete current list.
         */
        const replaceUnitMembers = (existing: Unit, incoming: Unit | UnitAssignments): void => {
            existing.users.length = 0;
            if (incoming.users.length > 0) {
                existing.users.push(...incoming.users);
            }
        };

        const acceptUnitComponentRevision = (id: number, component: UnitComponent, revision?: number): boolean => {
            if (revision === undefined || revision <= 0) return true;
            let revisions = unitComponentRevisions.get(id);
            if (!revisions) {
                revisions = new Map();
                unitComponentRevisions.set(id, revisions);
            }
            const current = revisions.get(component);
            if (current && revision <= current.revision) return false;
            revisions.set(component, { revision });
            const aggregate = unitRevisions.get(id)?.revision ?? 0;
            if (revision > aggregate) unitRevisions.set(id, { revision });
            return true;
        };

        const setUnitComponentTombstone = (id: number, revision: number): void => {
            const revisions = new Map<UnitComponent, ProjectionRevision>();
            for (const component of ['spec', 'members', 'status'] as UnitComponent[]) {
                revisions.set(component, { revision, deletedAt: Date.now() });
            }
            unitComponentRevisions.set(id, revisions);
        };

        /**
         * Adds or updates a unit in the store.
         * @param {Unit} unit - The unit to add or update.
         */
        const addOrUpdateUnit = (unit: Unit, kvRevision?: number): boolean => {
            const currentRevision = unitRevisions.get(unit.id)?.revision ?? 0;
            if (kvRevision !== undefined && kvRevision > 0 && kvRevision <= currentRevision) {
                logger.debug('Ignoring stale unit projection', {
                    unitId: unit.id,
                    kvRevision,
                    currentRevision,
                });
                return false;
            }

            const existing = units.value.get(unit.id);
            if (!existing) {
                units.value.set(unit.id, normalizeUnit(unit));
            } else {
                updateUnitSpec(existing, unit);
                replaceUnitMembers(existing, unit);

                updateUnitStatus(unit.status);
            }
            if (kvRevision !== undefined && kvRevision > 0) {
                unitRevisions.set(unit.id, { revision: kvRevision });
                for (const component of ['spec', 'members', 'status'] as UnitComponent[]) {
                    acceptUnitComponentRevision(unit.id, component, kvRevision);
                }
            }

            return true;
        };

        /**
         * Updates the status of a unit.
         * @param {UnitStatus | undefined} status - The new status of the unit.
         */
        const updateUnitStatus = (status: UnitStatus | undefined): void => {
            if (!status) return;
            const u = units.value.get(status.unitId);
            if (!u) {
                logger.warn('Processed Unit Status for unknown unit:', status.unitId);
                return;
            }

            status.unit = undefined;
            if (!u.status) {
                u.status = status;
            } else {
                // Don't set user added / removed for status
                if (status.status === StatusUnit.USER_ADDED || status.status === StatusUnit.USER_REMOVED) return;

                if (status.id > 0 && u.status.id >= status.id) return;

                // Normal status update
                u.status.id = status.id;
                u.status.createdAt = status.createdAt;
                u.status.unitId = status.unitId;
                u.status.status = status.status;
                u.status.reason = status.reason;
                u.status.code = status.code;
                u.status.userId = status.userId;
                u.status.user = status.user;
                u.status.x = status.x;
                u.status.y = status.y;
                u.status.postal = status.postal;
                u.status.creator = status.creator;
                u.status.creatorId = status.creatorId;
                u.status.creatorJob = status.creatorJob;
            }
        };

        /**
         * Sets the user's own unit.
         * @param {number | undefined} id - The ID of the unit to set as the user's own, or undefined to unset.
         */
        const setOwnUnit = (id: number | undefined): void => {
            if (ownUnitId.value !== id) clearPendingDispatchExpiries();
            ownUnitId.value = id;
        };

        /**
         * Removes a unit from the store.
         * @param {number} id - The ID of the unit to remove.
         */
        const removeUnit = (id: number, kvRevision?: number): void => {
            const currentRevision = unitRevisions.get(id)?.revision ?? 0;
            if (kvRevision !== undefined && kvRevision > 0 && kvRevision <= currentRevision) return;

            if (ownUnitId.value === id) {
                setOwnUnit(undefined);
            }
            units.value.delete(id);
            if (kvRevision !== undefined && kvRevision > 0) {
                unitRevisions.set(id, { revision: kvRevision, deletedAt: Date.now() });
                setUnitComponentTombstone(id, kvRevision);
            } else if (currentRevision > 0) {
                unitRevisions.set(id, { revision: currentRevision, deletedAt: Date.now() });
            }
        };

        // Dispatches
        /**
         * Checks if a unit is assigned to a dispatch.
         * @param {Dispatch} dsp - The dispatch to check.
         * @param {number | undefined} unit - The ID of the unit to check.
         * @returns {boolean} True if the unit is assigned to the dispatch, false otherwise.
         */
        const checkIfUnitAssignedToDispatch = (dsp: Dispatch, unit: number | undefined): boolean => {
            if (!unit) return false;
            return dsp.units.findIndex((u) => u.unitId === unit) > -1;
        };

        /**
         * Adds or updates a dispatch in the store.
         * @param {Dispatch} dispatchObj - The dispatch to add or update.
         */
        const addOrUpdateDispatch = (dispatchObj: Dispatch, kvRevision?: number): void => {
            const currentRevision = dispatchRevisions.get(dispatchObj.id)?.revision ?? 0;
            if (kvRevision !== undefined && kvRevision > 0 && kvRevision <= currentRevision) {
                return;
            }

            const existing = dispatches.value.get(dispatchObj.id);
            if (!existing) {
                dispatches.value.set(dispatchObj.id, normalizeDispatch(dispatchObj));
            } else {
                existing.createdAt = dispatchObj.createdAt;
                existing.updatedAt = dispatchObj.updatedAt;
                existing.jobs = dispatchObj.jobs;
                existing.message = dispatchObj.message;
                existing.description = dispatchObj.description;
                existing.attributes = dispatchObj.attributes;
                existing.references = dispatchObj.references;
                existing.x = dispatchObj.x;
                existing.y = dispatchObj.y;
                existing.anon = dispatchObj.anon;
                existing.creatorId = dispatchObj.creatorId;
                existing.creator = dispatchObj.creator;

                existing.units.length = 0;
                if (dispatchObj.units.length > 0) {
                    existing.units.push(...dispatchObj.units);
                }

                updateDispatchStatus(dispatchObj.status);
            }
            if (kvRevision !== undefined && kvRevision > 0) {
                dispatchRevisions.set(dispatchObj.id, { revision: kvRevision });
                for (const component of ['spec', 'assignments', 'status'] as DispatchComponent[]) {
                    acceptDispatchComponentRevision(dispatchObj.id, component, kvRevision);
                }
            }
            handleDispatchAssignment(dispatchObj);
        };

        const acceptDispatchComponentRevision = (id: number, component: DispatchComponent, revision?: number): boolean => {
            if (revision === undefined || revision <= 0) return true;
            let revisions = dispatchComponentRevisions.get(id);
            if (!revisions) {
                revisions = new Map();
                dispatchComponentRevisions.set(id, revisions);
            }
            const current = revisions.get(component);
            if (current && revision <= current.revision) return false;
            revisions.set(component, { revision });
            const aggregate = dispatchRevisions.get(id)?.revision ?? 0;
            if (revision > aggregate) dispatchRevisions.set(id, { revision });
            return true;
        };

        /**
         * Updates the status of a dispatch.
         * @param {DispatchStatus | undefined} status - The new status of the dispatch.
         */
        const updateDispatchStatus = (status: DispatchStatus | undefined): boolean => {
            if (!status) return false;
            const disp = dispatches.value.get(status.dispatchId);
            if (!disp) {
                logger.warn('Processed Dispatch Status for unknown dispatch:', status.dispatchId, status);
                return false;
            }
            status.unit = undefined;

            // Unit assignment events stay in feed, but do not become dispatch's current status.
            if (isTransientDispatchUnitStatus(status.status)) {
                if (status.status === StatusDispatch.UNIT_UNASSIGNED) {
                    const idx = disp.units.findIndex((ua) => ua.unitId === status.unitId);
                    if (idx > -1) {
                        disp.units.splice(idx, 1);
                    }
                }
                return true;
            }

            // Acceptance/decline events still drive per-unit assignment
            // handling below, but must not regress the aggregate display while
            // another unit has already moved the dispatch into active work.
            if (
                (status.status === StatusDispatch.UNIT_ACCEPTED || status.status === StatusDispatch.UNIT_DECLINED) &&
                disp.units.length > 0 &&
                isOperationalDispatchStatus(disp.status?.status)
            ) {
                return true;
            }

            if (!disp.status) {
                disp.status = status;
            } else {
                if (status.id > 0 && disp.status.id >= status.id) {
                    logger.debug('Ignoring stale dispatch status', {
                        dispatchId: status.dispatchId,
                        statusId: status.id,
                        currentStatusId: disp.status.id,
                    });
                    return false;
                }

                disp.status.id = status.id;
                disp.status.createdAt = status.createdAt;
                disp.status.dispatchId = status.dispatchId;
                disp.status.unitId = status.unitId;
                disp.status.status = status.status;
                disp.status.reason = status.reason;
                disp.status.code = status.code;
                disp.status.userId = status.userId;
                disp.status.user = status.user;
                disp.status.x = status.x;
                disp.status.y = status.y;
                disp.status.postal = status.postal;
                disp.status.creatorJob = status.creatorJob;
            }

            return true;
        };

        const ensureDispatchProjection = (id: number): Dispatch => {
            let dispatchObj = dispatches.value.get(id);
            if (!dispatchObj) {
                dispatchObj = normalizeDispatch({
                    id,
                    jobs: { jobs: [] },
                    message: '',
                    x: 0,
                    y: 0,
                    anon: false,
                    units: [],
                } as Dispatch);
                dispatches.value.set(id, dispatchObj);
            }
            return dispatchObj;
        };

        /**
         * Removes a dispatch from the store.
         * @param {number} id - The ID of the dispatch to remove.
         */
        const removeDispatch = (id: number, kvRevision?: number): void => {
            const currentRevision = dispatchRevisions.get(id)?.revision ?? 0;
            if (kvRevision !== undefined && kvRevision > 0 && kvRevision <= currentRevision) {
                return;
            }

            removePendingDispatch(id);
            removeOwnDispatch(id);
            dispatches.value.delete(id);
            if (kvRevision !== undefined && kvRevision > 0) {
                dispatchRevisions.set(id, { revision: kvRevision, deletedAt: Date.now() });
                const revisions = new Map<DispatchComponent, ProjectionRevision>();
                for (const component of ['spec', 'assignments', 'status'] as DispatchComponent[]) {
                    revisions.set(component, { revision: kvRevision, deletedAt: Date.now() });
                }
                dispatchComponentRevisions.set(id, revisions);
            } else if (currentRevision > 0) {
                dispatchRevisions.set(id, { revision: currentRevision, deletedAt: Date.now() });
            }
        };

        /**
         * Adds or updates a dispatch in the user's own dispatches.
         * @param {number} id - The ID of the dispatch to add or update.
         */
        const addOrUpdateOwnDispatch = (id: number): void => {
            if (!ownDispatches.value.includes(id)) {
                ownDispatches.value.push(id);
            }
        };

        /**
         * Handles the assignment of a dispatch to the user's own unit.
         * @param {Dispatch} dsp - The dispatch to handle.
         */
        const handleDispatchAssignment = (dsp: Dispatch): void => {
            if (!ownUnitId.value) return;
            const assignment = dsp.units.find((ua) => ua.unitId === ownUnitId.value);
            if (!assignment) {
                // If not assigned, remove from pending/own if present
                if (!pendingDispatches.value.includes(dsp.id) && !ownDispatches.value.includes(dsp.id)) return;
                removePendingDispatch(dsp.id);
                removeOwnDispatch(dsp.id);
            } else {
                // If dispatch is ended, remove from pending
                if (dsp.status?.status === StatusDispatch.CANCELLED || dsp.status?.status === StatusDispatch.COMPLETED) {
                    removePendingDispatch(dsp.id);
                    return;
                }
                // If no expiration => accepted
                if (!assignment.expiresAt) {
                    removePendingDispatch(dsp.id);
                    addOrUpdateOwnDispatch(dsp.id);
                } else {
                    // else => it's pending
                    if (toDate(assignment.expiresAt).getTime() <= Date.now() - timeCorrection.value) {
                        removePendingDispatch(dsp.id);
                        return;
                    }
                    addOrUpdatePendingDispatch(dsp.id);
                    schedulePendingDispatchExpiry(dsp.id, assignment.expiresAt);
                }
            }
        };

        /**
         * Adds or updates a dispatch in the pending dispatches.
         * @param {number} id - The ID of the dispatch to add or update.
         */
        const addOrUpdatePendingDispatch = (id: number): void => {
            if (!pendingDispatches.value.includes(id)) {
                pendingDispatches.value.push(id);
                notifications.add({
                    title: { key: 'notifications.centrum.store.assigned_dispatch.title', parameters: {} },
                    description: { key: 'notifications.centrum.store.assigned_dispatch.content', parameters: {} },
                    type: NotificationType.INFO,
                    actions: getNotificationActions(),
                });

                dispatchAssigned.play();
            }
        };

        const rebuildOwnDispatches = (): void => {
            clearPendingDispatchExpiries();
            const own = [] as number[];
            const pending = [] as number[];
            if (ownUnitId.value !== undefined) {
                dispatches.value.forEach((dsp) => {
                    const assignment = dsp.units.find((ua) => ua.unitId === ownUnitId.value);
                    if (
                        !assignment ||
                        dsp.status?.status === StatusDispatch.CANCELLED ||
                        dsp.status?.status === StatusDispatch.COMPLETED
                    ) {
                        return;
                    }

                    if (assignment.expiresAt && toDate(assignment.expiresAt).getTime() > Date.now() - timeCorrection.value) {
                        pending.push(dsp.id);
                        schedulePendingDispatchExpiry(dsp.id, assignment.expiresAt);
                    } else {
                        if (!assignment.expiresAt) own.push(dsp.id);
                    }
                });
            }

            ownDispatches.value = own;
            pendingDispatches.value = pending;
        };

        const beginDemoSession = (): void => {
            if (isDemo.value) return;

            const { activeChar } = useAuth();
            const job = activeChar.value?.job ?? '';
            const now = demoTimestamp();
            const unit: Unit = {
                id: demoUnitId,
                job,
                jobLabel: activeChar.value?.jobLabel,
                sortOrder: 1,
                name: 'Demo Unit One',
                initials: 'D1',
                color: '#2563eb',
                icon: 'i-mdi-car-emergency',
                description: 'Example unit for the Centrum guide.',
                homePostal: '123',
                users: [],
                status: {
                    id: 1,
                    createdAt: now,
                    unitId: demoUnitId,
                    status: StatusUnit.AVAILABLE,
                },
            };
            const secondUnit: Unit = {
                id: demoSecondUnitId,
                job,
                jobLabel: activeChar.value?.jobLabel,
                sortOrder: 2,
                name: 'Demo Unit Two',
                initials: 'D2',
                color: '#16a34a',
                icon: 'i-mdi-car',
                description: 'A second example unit.',
                users: [],
                status: {
                    id: 1,
                    createdAt: now,
                    unitId: demoSecondUnitId,
                    status: StatusUnit.AVAILABLE,
                },
            };
            const dispatch: Dispatch = {
                id: demoDispatchId,
                jobs: { jobs: [{ name: job, label: activeChar.value?.jobLabel ?? job }] },
                createdAt: now,
                message: 'Example incoming dispatch',
                description: 'This dispatch is part of the Centrum guide.',
                x: 0,
                y: 0,
                postal: '123',
                anon: false,
                units: [
                    {
                        dispatchId: demoDispatchId,
                        unitId: demoUnitId,
                        unit,
                        createdAt: now,
                        expiresAt: {
                            timestamp: {
                                seconds: Math.floor(Date.now() / 1000) + 15 * 60,
                                nanos: 0,
                            },
                        },
                    },
                ],
                status: {
                    id: 1,
                    createdAt: now,
                    dispatchId: demoDispatchId,
                    status: StatusDispatch.NEW,
                },
            };
            const assignedDispatch: Dispatch = {
                ...dispatch,
                id: demoAssignedDispatchId,
                message: 'Example assigned dispatch',
                units: [{ ...dispatch.units[0]!, expiresAt: undefined }],
                status: {
                    ...dispatch.status!,
                    dispatchId: demoAssignedDispatchId,
                    status: StatusDispatch.EN_ROUTE,
                },
            };

            const { activeChar: currentCharacter } = useAuth();
            if (currentCharacter.value?.userId !== undefined) {
                unit.users.push({ unitId: demoUnitId, userId: currentCharacter.value.userId });
            }

            demoSnapshot = {
                settings: settings.value,
                acls: acls.value,
                dispatchers: dispatchers.value,
                feed: feed.value,
                isDispatcher: isDispatcher.value,
                isCenter: isCenter.value,
                units: units.value,
                dispatches: dispatches.value,
                ownUnitId: ownUnitId.value,
                ownDispatches: [...ownDispatches.value],
                pendingDispatches: [...pendingDispatches.value],
            };

            clearPendingDispatchExpiries();
            isDemo.value = true;
            settings.value = {
                ...(settings.value ?? {}),
                job,
                enabled: true,
                mode: CentrumMode.SIMPLIFIED,
                fallbackMode: CentrumMode.SIMPLIFIED,
                type: CentrumType.DISPATCH,
                public: false,
            };
            dispatchers.value = [];
            feed.value = [];
            units.value = new Map([
                [unit.id, unit],
                [secondUnit.id, secondUnit],
            ]);
            dispatches.value = new Map([
                [dispatch.id, dispatch],
                [assignedDispatch.id, assignedDispatch],
            ]);
            ownUnitId.value = demoUnitId;
            ownDispatches.value = [demoAssignedDispatchId];
            pendingDispatches.value = [demoDispatchId];
        };

        const endDemoSession = async (restartStreamAfter = true): Promise<void> => {
            if (!isDemo.value || !demoSnapshot) return;

            const snapshot = demoSnapshot;
            demoSnapshot = undefined;
            clearPendingDispatchExpiries();
            settings.value = snapshot.settings;
            acls.value = snapshot.acls;
            dispatchers.value = snapshot.dispatchers;
            feed.value = snapshot.feed;
            isDispatcher.value = snapshot.isDispatcher;
            isCenter.value = snapshot.isCenter;
            units.value = snapshot.units;
            dispatches.value = snapshot.dispatches;
            ownUnitId.value = snapshot.ownUnitId;
            ownDispatches.value = snapshot.ownDispatches;
            pendingDispatches.value = snapshot.pendingDispatches;
            isDemo.value = false;

            if (restartStreamAfter && abort.value && !abort.value.signal.aborted) {
                await restartStream();
            }
        };

        const joinDemoUnit = (id: number): void => {
            if (!isDemo.value) return;
            const unit = units.value.get(id);
            if (!unit) return;

            const { activeChar } = useAuth();
            const userId = activeChar.value?.userId;
            if (userId !== undefined && !unit.users.some((user) => user.userId === userId)) {
                unit.users.push({ unitId: id, userId });
            }
            setOwnUnit(id);
            pendingDispatches.value = [demoDispatchId];
        };

        const leaveDemoUnit = (): void => {
            if (!isDemo.value) return;
            const unit = getOwnUnit.value;
            const { activeChar } = useAuth();
            if (unit && activeChar.value?.userId !== undefined) {
                unit.users = unit.users.filter((user) => user.userId !== activeChar.value?.userId);
            }
            setOwnUnit(undefined);
            ownDispatches.value = [];
            pendingDispatches.value = [];
        };

        const takeDemoDispatches = (ids: number[], response: TakeDispatchResp): void => {
            if (!isDemo.value) return;

            ids.forEach((id) => {
                if (response === TakeDispatchResp.ACCEPTED) {
                    removePendingDispatch(id);
                    addOrUpdateOwnDispatch(id);
                    const dispatch = dispatches.value.get(id);
                    const assignment = dispatch?.units.find((unit) => unit.unitId === ownUnitId.value);
                    if (assignment) assignment.expiresAt = undefined;
                } else if (response === TakeDispatchResp.DECLINED) {
                    removePendingDispatch(id);
                    const dispatch = dispatches.value.get(id);
                    if (dispatch) dispatch.units = dispatch.units.filter((unit) => unit.unitId !== ownUnitId.value);
                }
            });
        };

        const updateDemoUnitStatus = (id: number, status: StatusUnit): void => {
            if (!isDemo.value) return;
            updateUnitStatus({ id: Date.now(), createdAt: demoTimestamp(), unitId: id, status });
        };

        const updateDemoDispatchStatus = (id: number, status: StatusDispatch): void => {
            if (!isDemo.value) return;
            updateDispatchStatus({ id: Date.now(), createdAt: demoTimestamp(), dispatchId: id, status });
        };

        // Dispatchers
        /**
         * Checks if the user is a dispatcher.
         * @param {number} [userId] - The ID of the user to check.
         * @returns {boolean} True if the user is a dispatcher, false otherwise.
         */
        const checkIfDispatcher = (userId?: number): boolean => {
            return !!dispatchers.value.find((d) => d.dispatchers.find((c) => c.userId === userId));
        };

        // Stream
        /**
         * Starts the centrum subscription and rebuilds its live projection.
         *
         * @returns {Promise<void>} A promise that resolves when the stream starts.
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

            if (!cleanupIntervalId.value) {
                cleanupIntervalId.value = setInterval(() => cleanup(), cleanupInterval);
            }

            try {
                const centrumCentrumClient = await getCentrumCentrumClient();
                if (abort.value !== streamAbort || streamAbort.signal.aborted) return;

                for await (const respRaw of reconnectingServerStream({
                    signal: streamAbort.signal,
                    initialDelayMs: initialReconnectBackoffTime * 1000,
                    maxDelayMs: maxBackOffTime * 1000,
                    create: (signal) => centrumCentrumClient.stream({}, { abort: signal }),
                    onState: (state) => {
                        streamState.value = state;
                    },
                    shouldRetry: (streamError) => {
                        const rpcError = streamError as RpcError;
                        return !(
                            rpcError.code === 'INVALID_ARGUMENT' && rpcError.message.includes('CentrumService.ErrDisabled')
                        );
                    },
                    onReady: () => {
                        reconnectBackoffTime.value = initialReconnectBackoffTime;
                        logger.debug('Centrum stream is ready');
                    },
                    onRetry: (streamError, delayMs) => {
                        reconnectBackoffTime.value = delayMs / 1000;
                        if (streamError !== undefined) {
                            errorHistory.value = [...errorHistory.value, getStreamErrorDetails(streamError)].slice(
                                -maxStreamErrorHistory,
                            );
                        }
                        logger.debug('Centrum stream reconnect scheduled', streamError, delayMs);
                    },
                })) {
                    // The gRPC stream may yield unknown, so cast to the expected type
                    const resp = respRaw as StreamResponse;
                    if (isDemo.value) continue;
                    error.value = undefined;

                    if (!resp || !resp.change) continue;

                    logger.debug('Received change - oneofKind:', resp.change.oneofKind);

                    if (resp.change.oneofKind === 'handshake') {
                        if (resp.change.handshake.serverTime) {
                            calculateTimeCorrection(resp.change.handshake.serverTime);
                        }

                        acls.value = resp.change.handshake.access;

                        if (resp.change.handshake.settings) {
                            const incomingSettings = resp.change.handshake.settings;
                            const wasDisabled =
                                settings.value?.job === incomingSettings.job && settings.value.enabled === false;
                            if (!incomingSettings.enabled && !wasDisabled) {
                                notifications.add({
                                    title: { key: 'notifications.centrum.disabled.title', parameters: {} },
                                    description: { key: 'notifications.centrum.disabled.content', parameters: {} },
                                    type: NotificationType.INFO,
                                    actions: getNotificationActions(),
                                });
                                logger.info('Centrum is disabled for job.');
                            } else if (settings.value !== undefined) {
                                logger.info('Centrum is enabled for job.');
                            }

                            setOrUpdateSettings(incomingSettings);
                        }
                    } else if (resp.change.oneofKind === 'latestState') {
                        logger.info(
                            'Latest state received. Dispatches:',
                            resp.change.latestState.dispatches.length,
                            'units:',
                            resp.change.latestState.units.length,
                        );

                        dispatchers.value.length = 0;
                        dispatchers.value.push(...(resp.change.latestState.dispatchers?.dispatchers ?? []));
                        isDispatcher.value = checkIfDispatcher(activeChar.value?.userId);

                        unitRevisions.clear();
                        unitComponentRevisions.clear();
                        units.value = new Map(resp.change.latestState.units.map((unit) => [unit.id, normalizeUnit(unit)]));
                        setOwnUnit(resp.change.latestState.ownUnitId);

                        dispatchRevisions.clear();
                        dispatchComponentRevisions.clear();
                        dispatches.value = new Map(
                            resp.change.latestState.dispatches.map((dispatchObj) => [
                                dispatchObj.id,
                                normalizeDispatch(dispatchObj),
                            ]),
                        );
                        rebuildOwnDispatches();
                        reconnectBackoffTime.value = initialReconnectBackoffTime;
                    } else if (resp.change.oneofKind === 'settings') {
                        // Send notification when centrum got enabled while it was previously disabled
                        if (settings.value && !settings.value.enabled && resp.change.settings.enabled) {
                            notifications.add({
                                title: { key: 'notifications.centrum.enabled.title', parameters: {} },
                                description: { key: 'notifications.centrum.enabled.content', parameters: {} },
                                type: NotificationType.INFO,
                                actions: getNotificationActions(),
                            });
                        }

                        setOrUpdateSettings(resp.change.settings);
                    } else if (resp.change.oneofKind === 'settingsDeleted') {
                        if (resp.change.settingsDeleted !== activeChar.value?.job) continue;

                        settings.value = undefined;
                        await restartStream();
                        return;
                    } else if (resp.change.oneofKind === 'dispatchers') {
                        const idx = dispatchers.value.findIndex(
                            (d) => resp.change.oneofKind === 'dispatchers' && d.job === resp.change.dispatchers.job,
                        );
                        if (idx > -1) {
                            dispatchers.value[idx] = resp.change.dispatchers;
                        } else {
                            dispatchers.value.push(resp.change.dispatchers);
                        }

                        isDispatcher.value = checkIfDispatcher(activeChar.value?.userId);
                    } else if (resp.change.oneofKind === 'unitDeleted') {
                        removeUnit(resp.change.unitDeleted, resp.kvRevision);
                    } else if (resp.change.oneofKind === 'unitUpdated') {
                        // Do not let an older membership snapshot for the prior
                        // unit overwrite ownUnitId after a user switches units.
                        if (!addOrUpdateUnit(resp.change.unitUpdated, resp.kvRevision)) {
                            continue;
                        }

                        // Check if user is in that unit
                        const idx = resp.change.unitUpdated.users.findIndex((u) => u.userId === activeChar.value?.userId);
                        if (idx > -1) {
                            // Already in unit
                            if (ownUnitId.value === resp.change.unitUpdated.id) {
                                continue;
                            }

                            setOwnUnit(resp.change.unitUpdated.id);

                            notifications.add({
                                title: { key: 'notifications.centrum.unitUpdated.joined.title', parameters: {} },
                                description: { key: 'notifications.centrum.unitUpdated.joined.content', parameters: {} },
                                type: NotificationType.SUCCESS,
                                actions: getNotificationActions(),
                            });

                            dispatches.value.forEach((d) => handleDispatchAssignment(d));
                        } else {
                            // User was removed from that unit
                            if (ownUnitId.value === resp.change.unitUpdated.id) {
                                notifications.add({
                                    title: { key: 'notifications.centrum.unitUpdated.removed.title', parameters: {} },
                                    description: { key: 'notifications.centrum.unitUpdated.removed.content', parameters: {} },
                                    type: NotificationType.WARNING,
                                    actions: getNotificationActions(),
                                });

                                setOwnUnit(undefined);
                                ownDispatches.value.length = 0;
                                pendingDispatches.value.length = 0;
                            }
                        }
                    } else if (resp.change.oneofKind === 'unitSpecUpdated') {
                        const spec = resp.change.unitSpecUpdated;
                        if (!acceptUnitComponentRevision(spec.id, 'spec', resp.kvRevision)) continue;
                        const existing = ensureUnitProjection(spec.id, spec.job);
                        updateUnitSpec(existing, spec);
                    } else if (resp.change.oneofKind === 'unitMembersUpdated') {
                        const members = resp.change.unitMembersUpdated;
                        if (!acceptUnitComponentRevision(members.unitId, 'members', resp.kvRevision)) continue;
                        const existing = ensureUnitProjection(members.unitId, members.job);

                        const { wasOwnUnit, isOwnUnit } = replaceUnitMembersWithTransition(
                            existing,
                            members,
                            activeChar.value?.userId,
                        );
                        if (isOwnUnit && !wasOwnUnit) {
                            setOwnUnit(members.unitId);
                            notifications.add({
                                title: { key: 'notifications.centrum.unitUpdated.joined.title', parameters: {} },
                                description: { key: 'notifications.centrum.unitUpdated.joined.content', parameters: {} },
                                type: NotificationType.SUCCESS,
                                actions: getNotificationActions(),
                            });
                            dispatches.value.forEach((d) => handleDispatchAssignment(d));
                        } else if (!isOwnUnit && wasOwnUnit && ownUnitId.value === members.unitId) {
                            notifications.add({
                                title: { key: 'notifications.centrum.unitUpdated.removed.title', parameters: {} },
                                description: { key: 'notifications.centrum.unitUpdated.removed.content', parameters: {} },
                                type: NotificationType.WARNING,
                                actions: getNotificationActions(),
                            });
                            setOwnUnit(undefined);
                            ownDispatches.value.length = 0;
                            pendingDispatches.value.length = 0;
                        }
                    } else if (resp.change.oneofKind === 'unitStatus') {
                        if (
                            resp.kvRevision > 0 &&
                            !acceptUnitComponentRevision(resp.change.unitStatus.unitId, 'status', resp.kvRevision)
                        ) {
                            continue;
                        }
                        const existing = units.value.get(resp.change.unitStatus.unitId);
                        if (!existing && resp.kvRevision <= 0) continue;
                        ensureUnitProjection(resp.change.unitStatus.unitId);
                        updateUnitStatus(resp.change.unitStatus);

                        if (isCenter.value) {
                            addFeedItem(resp.change.unitStatus);
                            continue;
                        }

                        // Check if the status is relevant to the current user
                        if (resp.change.unitStatus.userId !== activeChar.value?.userId) {
                            continue;
                        }

                        if (resp.change.unitStatus.status === StatusUnit.USER_ADDED) {
                            // User is in unit
                            if (ownUnitId.value === resp.change.unitStatus.unitId) {
                                continue;
                            }

                            setOwnUnit(resp.change.unitStatus.unitId);

                            notifications.add({
                                title: { key: 'notifications.centrum.unitUpdated.joined.title', parameters: {} },
                                description: { key: 'notifications.centrum.unitUpdated.joined.content', parameters: {} },
                                type: NotificationType.SUCCESS,
                                actions: getNotificationActions(),
                            });

                            dispatches.value.forEach((d) => handleDispatchAssignment(d));
                        } else if (resp.change.unitStatus.status === StatusUnit.USER_REMOVED) {
                            if (!ownUnitId.value || ownUnitId.value !== resp.change.unitStatus.unitId) {
                                continue;
                            }

                            notifications.add({
                                title: { key: 'notifications.centrum.unitUpdated.removed.title', parameters: {} },
                                description: { key: 'notifications.centrum.unitUpdated.removed.content', parameters: {} },
                                type: NotificationType.WARNING,
                                actions: getNotificationActions(),
                            });

                            setOwnUnit(undefined);
                            ownDispatches.value.length = 0;
                            pendingDispatches.value.length = 0;
                        }
                    } else if (resp.change.oneofKind === 'dispatchDeleted') {
                        removeDispatch(resp.change.dispatchDeleted, resp.kvRevision);
                    } else if (resp.change.oneofKind === 'dispatchUpdated') {
                        addOrUpdateDispatch(resp.change.dispatchUpdated, resp.kvRevision);
                    } else if (resp.change.oneofKind === 'dispatchSpecUpdated') {
                        const spec = resp.change.dispatchSpecUpdated;
                        if (!acceptDispatchComponentRevision(spec.id, 'spec', resp.kvRevision)) continue;
                        const existing = ensureDispatchProjection(spec.id);
                        existing.createdAt = spec.createdAt;
                        existing.updatedAt = spec.updatedAt;
                        existing.jobs = spec.jobs;
                        existing.message = spec.message;
                        existing.description = spec.description;
                        existing.attributes = spec.attributes;
                        existing.x = spec.x;
                        existing.y = spec.y;
                        existing.postal = spec.postal;
                        existing.anon = spec.anon;
                        existing.creatorId = spec.creatorId;
                        existing.creator = spec.creator;
                        existing.references = spec.references;
                    } else if (resp.change.oneofKind === 'dispatchAssignmentsUpdated') {
                        const assignments = resp.change.dispatchAssignmentsUpdated;
                        if (!acceptDispatchComponentRevision(assignments.dispatchId, 'assignments', resp.kvRevision)) continue;
                        const existing = ensureDispatchProjection(assignments.dispatchId);
                        existing.units.length = 0;
                        existing.units.push(...assignments.units);
                        handleDispatchAssignment(existing);
                    } else if (resp.change.oneofKind === 'dispatchStatus') {
                        const ds = resp.change.dispatchStatus;

                        if (resp.kvRevision > 0 && !acceptDispatchComponentRevision(ds.dispatchId, 'status', resp.kvRevision)) {
                            continue;
                        }

                        const existing = dispatches.value.get(ds.dispatchId);
                        if (!existing && resp.kvRevision <= 0) continue;
                        const dispatch = ensureDispatchProjection(ds.dispatchId);
                        if (isCenter.value) addFeedItem(ds);

                        const statusApplied = updateDispatchStatus(ds);
                        if (statusApplied) handleDispatchAssignment(dispatch);

                        if (ds.status === StatusDispatch.COMPLETED) {
                            // Play sound if one of the user's own dispatches got completed
                            if (ownDispatches.value.includes(ds.dispatchId)) {
                                dispatchCompleted.play();
                            }
                        } else if (ds.status === StatusDispatch.ARCHIVED) {
                            if (statusApplied) removeDispatch(ds.dispatchId);
                            continue;
                        } else if (ds.status === StatusDispatch.NEED_ASSISTANCE) {
                            dispatchSOS.play();
                        }

                        // If update is from the user
                        if (ownUnitId.value === ds.unitId) {
                            if (ds.status === StatusDispatch.UNIT_ACCEPTED) {
                                removePendingDispatch(ds.dispatchId);
                                addOrUpdateOwnDispatch(ds.dispatchId);
                            } else if (
                                ds.status === StatusDispatch.UNIT_DECLINED ||
                                ds.status === StatusDispatch.UNIT_UNASSIGNED
                            ) {
                                const d = dispatches.value.get(ds.dispatchId);
                                if (!d) {
                                    continue;
                                }
                                removeDispatchAssignments(d, ds.unitId);
                            }
                        }
                    } else {
                        logger.warn('Unknown change received - oneofKind:' + resp.change.oneofKind);
                    }
                }
            } catch (e) {
                const rpcError = e as RpcError;

                // Handle stream cancellation or abortion
                if (rpcError.code === 'CANCELLED' || rpcError.code === 'ABORTED') {
                    error.value = undefined;
                    if (abort.value === streamAbort && !streamAbort.signal.aborted) {
                        await restartStream();
                    }
                    return;
                }

                // Handle specific centrum disabled error
                if (rpcError.code === 'INVALID_ARGUMENT' && rpcError.message.includes('CentrumService.ErrDisabled')) {
                    settings.value = {
                        enabled: false,
                        type: CentrumType.DISPATCH,
                        mode: CentrumMode.UNSPECIFIED,
                        fallbackMode: CentrumMode.UNSPECIFIED,
                        job: '',
                        timings: undefined,
                        public: false,
                    };

                    notifications.add({
                        title: { key: 'notifications.centrum.disabled.title', parameters: {} },
                        description: { key: 'notifications.centrum.disabled.content', parameters: {} },
                        type: NotificationType.INFO,
                        actions: getNotificationActions(),
                    });
                    logger.info('Centrum is disabled for job, stopping stream.');
                    return;
                }

                // Log and handle other errors
                logger.error('Stream failed', rpcError.code, rpcError.message, rpcError.cause);
                errorHistory.value = [...errorHistory.value, getStreamErrorDetails(e)].slice(-maxStreamErrorHistory);
                streamState.value = 'error';

                if (abort.value === streamAbort && !streamAbort.signal.aborted) {
                    await restartStream();
                } else {
                    error.value = rpcError;
                }
            }

            logger.debug('Stream ended');
        };

        /**
         * Stops the centrum subscription; `end` marks a permanent lifecycle stop.
         *
         * @param {boolean} [end] - Whether to end the stream completely.
         * @returns {Promise<void>} A promise that resolves when the stream stops.
         */
        const stopStream = async (end?: boolean): Promise<void> => {
            if (end === true) {
                stopping.value = true;
                streamState.value = 'stopped';
                clearPendingDispatchExpiries();
            } else {
                streamState.value = 'reconnecting';
            }

            if (abort.value) {
                abort.value.abort();
                logger.debug('Stopping Stream');
            }
            if (stopping.value && cleanupIntervalId.value) {
                clearInterval(cleanupIntervalId.value);
                cleanupIntervalId.value = undefined;
            }

            // Remove all dispatch layers from the settings
            const settingsStore = useSettingsStore();
            acls.value?.dispatches?.jobs.forEach((job) => settingsStore.removeLivemapLayer(`dispatches_job_${job.job}`));

            abort.value = undefined;
        };

        /**
         * Restarts after a projection/settings change or a non-wrapper failure.
         *
         * @returns {Promise<void>} A promise that resolves when the stream restarts.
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
            useTimeoutFn(() => {
                if (!stopping.value) {
                    startStream();
                }
            }, reconnectBackoffTime.value * 1000);
        };

        /**
         * Restart immediately after the committed auth context changes.
         * Authorization changes should not use transport-reconnect backoff.
         */
        const restartForAuthContext = async (): Promise<void> => {
            // Do not show the previous job's projection while the replacement
            // stream is authorizing and loading its first snapshot.
            error.value = undefined;
            acls.value = undefined;
            settings.value = undefined;
            isDispatcher.value = false;
            dispatchers.value.length = 0;
            feed.value.length = 0;
            units.value = new Map();
            dispatches.value = new Map();
            unitRevisions.clear();
            unitComponentRevisions.clear();
            dispatchRevisions.clear();
            dispatchComponentRevisions.clear();
            ownUnitId.value = undefined;
            ownDispatches.value.length = 0;
            pendingDispatches.value.length = 0;
            clearPendingDispatchExpiries();

            await restartAuthContextStream({ abort: abort.value, isStopping: () => stopping.value }, stopStream, startStream);
        };

        const auth = useAuth();
        watch(
            [() => auth.keys.userState.value, () => auth.isQueryTransitioning.value],
            createAuthContextRestartHandler(auth.keys.userState.value, () => void restartForAuthContext()),
            { flush: 'sync' },
        );

        // Helpers
        /**
         * Calculates the time correction based on the server time.
         * @param {Timestamp} serverTime - The server time to calculate the correction from.
         */
        const calculateTimeCorrection = (serverTime: Timestamp): void => {
            const now = new Date().getTime();
            const st = toDate(serverTime).getTime();

            const correction = now - st;
            timeCorrection.value = Math.floor(correction);

            logger.debug(
                'Calculated time correction - Now:',
                now,
                'Server Time:',
                st,
                'Time Correction (seconds):',
                timeCorrection.value / 1000,
            );
        };

        /**
         * Adds an item to the feed.
         * @param {DispatchStatus | UnitStatus} item - The item to add to the feed.
         */
        const addFeedItem = (item: DispatchStatus | UnitStatus): void => {
            const isDispatchStatus = 'dispatchId' in item;
            const idx = feed.value.findIndex((fi) => fi.id === item.id && 'dispatchId' in fi === isDispatchStatus);
            if (idx === -1) {
                feed.value.unshift(item);
                if (feed.value.length > maxFeedItems) {
                    feed.value.length = maxFeedItems;
                }
            }
        };

        /**
         * Checks if the user can perform a specific action.
         * @param {canDoAction} action - The action to check.
         * @param {Dispatch} [dispatchParam] - The dispatch parameter for the action.
         * @returns {boolean} True if the user can perform the action, false otherwise.
         */
        const canDo = (action: canDoAction, dispatchParam?: Dispatch): boolean => {
            const { can } = useAuth();

            switch (action) {
                case 'TakeControl':
                    return can('centrum.CentrumService/TakeControl').value;
                case 'TakeDispatch':
                    return (
                        can('centrum.DispatchesService/TakeDispatch').value &&
                        getCurrentMode.value !== CentrumMode.CENTRAL_COMMAND
                    );
                case 'AssignDispatch':
                    return can('centrum.CentrumService/TakeControl').value;
                case 'UpdateDispatchStatus':
                    return (
                        dispatchParam !== undefined &&
                        can('centrum.DispatchesService/TakeDispatch').value &&
                        checkIfUnitAssignedToDispatch(dispatchParam, ownUnitId.value)
                    );
                case 'UpdateUnitStatus':
                    return can('centrum.DispatchesService/TakeDispatch').value;
                default:
                    return false;
            }
        };

        /**
         * Runs cleanup tasks for the centrum store.
         * @returns {Promise<void>} A promise that resolves when cleanup is complete.
         */
        const cleanup = async (): Promise<void> => {
            if (isDemo.value) return;
            logger.debug('Running cleanup tasks');
            const now = new Date().getTime() - timeCorrection.value;

            pruneRevisionTombstones(unitRevisions);
            pruneComponentRevisionTombstones(unitComponentRevisions);
            pruneRevisionTombstones(dispatchRevisions);
            pruneComponentRevisionTombstones(dispatchComponentRevisions);

            // Cleanup pending dispatches
            for (const pd of [...pendingDispatches.value]) {
                if (!dispatches.value.has(pd)) {
                    removePendingDispatch(pd);
                } else {
                    const dsp = dispatches.value.get(pd);
                    const assignment = dsp?.units.find((ua) => ua.unitId === ownUnitId.value);
                    if (assignment?.expiresAt && now >= toDate(assignment.expiresAt).getTime()) {
                        removePendingDispatch(pd);
                    }
                }
            }

            let count = 0;
            let skipped = 0;
            dispatches.value.forEach((d) => {
                const endTime = now - toDate(d.status?.createdAt ?? d.createdAt).getTime();
                if (endTime >= dispatchEndOfLifeTime) {
                    removeDispatch(d.id);
                    count++;
                    return;
                }

                if (
                    d.status?.status !== StatusDispatch.COMPLETED &&
                    d.status?.status !== StatusDispatch.CANCELLED &&
                    d.status?.status !== StatusDispatch.ARCHIVED
                ) {
                    skipped++;
                    return;
                }

                if (endTime >= cleanupInterval) {
                    removeDispatch(d.id);
                    count++;
                    return;
                }

                removeDispatchAssignments(d);
                skipped++;
            });

            if (feed.value.length > maxFeedItems) {
                feed.value.length = maxFeedItems;
            }

            if (count > 0) {
                logger.debug('Cleaned up dispatches, count:', count, 'skipped:', skipped);
            }
        };

        /**
         * Removes assignments from a dispatch.
         * @param {Dispatch} dispatchObj - The dispatch to remove assignments from.
         * @param {number} [unitId] - The ID of the unit to remove assignments for.
         */
        const removeDispatchAssignments = (dispatchObj: Dispatch, unitId?: number): void => {
            removeOwnDispatch(dispatchObj.id);
            removePendingDispatch(dispatchObj.id);

            const now = new Date().getTime() - timeCorrection.value;
            // If a particular unit was unassigned
            if (unitId) {
                dispatchObj.units = dispatchObj.units.filter((u) => u.unitId !== unitId);
                return;
            }

            // Remove stale pending assignments
            dispatchObj.units = dispatchObj.units.filter((ua) => {
                if (!ua.expiresAt) {
                    return true;
                }
                return now - toDate(ua.expiresAt).getTime() < cleanupInterval;
            });
        };

        /**
         * Gets the notification actions for the centrum store.
         * @returns {NotificationActionI18n[]} The notification actions.
         */
        const getNotificationActions = (): NotificationActionI18n[] => {
            const route = useRoute();
            if (route.path !== '/dispatch' && route.path !== '/livemap') {
                return [
                    {
                        label: { key: 'common.click_here', parameters: {} },
                        to: '/livemap',
                    },
                ];
            }
            return [];
        };

        /**
         * Self-assigns the user to a dispatch.
         * @param {number} id - The ID of the dispatch to self-assign to.
         * @returns {Promise<void>} A promise that resolves when the self-assignment is complete.
         */
        const selfAssign = async (id: number): Promise<void> => {
            if (isDemo.value) {
                takeDemoDispatches([id], TakeDispatchResp.ACCEPTED);
                return;
            }

            if (ownUnitId.value === undefined) {
                notifications.add({
                    title: { key: 'notifications.centrum.unitUpdated.not_in_unit.title', parameters: {} },
                    description: { key: 'notifications.centrum.unitUpdated.not_in_unit.content', parameters: {} },
                    type: NotificationType.ERROR,
                });

                return;
            }

            const centrumDispatchesClient = await getCentrumDispatchesClient();

            try {
                const call = centrumDispatchesClient.takeDispatch({
                    dispatchIds: [id],
                    resp: TakeDispatchResp.ACCEPTED,
                });
                await call;
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        /**
         * Updates the dispatchers in the centrum store.
         * @param {number[]} toRemove - The IDs of the dispatchers to remove.
         * @returns {Promise<void>} A promise that resolves when the dispatchers are updated.
         */
        const updateDispatchers = async (toRemove: number[]): Promise<void> => {
            const centrumCentrumClient = await getCentrumCentrumClient();

            try {
                const call = centrumCentrumClient.updateDispatchers({
                    toRemove: toRemove,
                });
                await call;
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        return {
            error,
            errorHistory,
            abort,
            cleanupIntervalId,
            stopping,
            streamState,
            reconnectBackoffTime,
            timeCorrection,
            isDemo,
            settings,
            acls,
            isDispatcher,
            dispatchers,
            feed,
            units,
            dispatches,
            ownUnitId,
            ownDispatches,
            pendingDispatches,
            isCenter,

            getCurrentMode,
            getJobDispatchers,
            anyDispatchersActive,
            getOwnUnit,
            getSortedUnits,
            getSortedDispatches,
            getSortedOwnDispatches,
            isMultiJob,

            setOrUpdateSettings,
            addOrUpdateUnit,
            updateUnitStatus,
            setOwnUnit,
            removeUnit,
            checkIfUnitAssignedToDispatch,
            addOrUpdateDispatch,
            rebuildOwnDispatches,
            updateDispatchStatus,
            beginDemoSession,
            endDemoSession,
            joinDemoUnit,
            leaveDemoUnit,
            takeDemoDispatches,
            updateDemoUnitStatus,
            updateDemoDispatchStatus,
            removeDispatch,
            addOrUpdateOwnDispatch,
            handleDispatchAssignment,
            addOrUpdatePendingDispatch,
            removePendingDispatch,
            checkIfDispatcher,
            startStream,
            stopStream,
            restartStream,
            restartForAuthContext,
            calculateTimeCorrection,
            addFeedItem,
            canDo,
            cleanup,
            removeDispatchAssignments,
            getNotificationActions,
            selfAssign,
            updateDispatchers,
        };
    },
    {
        persist: false,
    },
);

if (import.meta.hot) {
    import.meta.hot.accept(acceptHMRUpdate(useCentrumStore, import.meta.hot));
}
