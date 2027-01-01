import type { DuplexStreamingCall } from '@protobuf-ts/runtime-rpc';
import { defineStore } from 'pinia';
import { revalidateCurrentRoutePermission } from '~/composables/auth/routePermission';
import { useGRPCWebsocketTransport } from '~/composables/grpcws';
import { notificationsEvents } from '~/composables/useClientUpdate';
import { useFaviconBlip } from '~/composables/useFaviconBlip';
import { notificationToastEvents } from '~/composables/useNotificationToasts';
import type { Notification } from '~/types/notifications';
import { getNotificationsNotificationsClient } from '~~/gen/ts/clients';
import type { ObjectEvent, ObjectType } from '~~/gen/ts/resources/notifications/clientview/clientview';
import type { AccountNotificationSettings } from '~~/gen/ts/resources/notifications/events/events';
import {
    NotificationCategory,
    NotificationType,
    type Notification as ProtoNotification,
} from '~~/gen/ts/resources/notifications/notifications';
import type { AccountGroupsChanged, UserInfoChanged } from '~~/gen/ts/resources/userinfo/userinfo';
import type { MarkNotificationsRequest, StreamRequest, StreamResponse } from '~~/gen/ts/services/notifications/notifications';
import { useCalendarStore } from './calendar';
import { useLawBookCacheStore } from './lawBookCache';
import { useMailerStore } from './mailer';

export const logger = useLogger('📣 Notificator');

// In seconds
const maxBackoffTime = 20;
const initialReconnectBackoffTime = 2;

export type AccountCapabilityAuthStore = Pick<
    ReturnType<typeof useAuthStore>,
    | 'canBeSuperuser'
    | 'canBeConfigAdmin'
    | 'setCanBeSuperuser'
    | 'setAccountCanBeConfigAdmin'
    | 'refreshCharacterSession'
    | 'beginQueryTransition'
    | 'commitQueryContext'
>;

type StreamActiveChar = ReturnType<typeof useAuth>['activeChar']['value'];

type StreamScope = {
    accountOnly: boolean;
    activeChar: StreamActiveChar;
    canListEmails: boolean;
};

type StreamCharScope = {
    accountOnly: false;
    activeChar: NonNullable<StreamActiveChar>;
    canListEmails: boolean;
};

const hasCharScope = (scope: StreamScope): scope is StreamCharScope => !scope.accountOnly && scope.activeChar !== null;

type WorkContextRefreshAuthStore = Pick<
    ReturnType<typeof useAuthStore>,
    'isSuperuser' | 'refreshCharacterSession' | 'refreshSessionJob'
>;

export const refreshTokenForCurrentWorkContext = async (authStore: WorkContextRefreshAuthStore): Promise<void> => {
    // A role-permission update must refresh the token for the current
    // effective work context. Re-selecting the character always starts at its
    // synchronized primary job, whereas this preserves a valid selected
    // secondary job (and falls back to primary only if that job was removed).
    if (authStore.isSuperuser) {
        await authStore.refreshCharacterSession();
    } else {
        await authStore.refreshSessionJob();
    }
};

export const shouldRestartNotificationStream = (
    currentAbort: AbortController | undefined,
    streamAbort: AbortController,
): boolean => currentAbort === streamAbort && !streamAbort.signal.aborted;

export function shouldApplyAccountSettings(
    currentAccountId: number | null,
    incomingAccountId: number,
    currentRevision: number,
    incomingRevision: number,
): boolean {
    return currentAccountId === incomingAccountId && incomingRevision > currentRevision;
}

export function shouldAnnounceBrowserDND(loaded: boolean, current: boolean, next: boolean): boolean {
    return loaded && current !== next;
}

export const handleAccountGroupsChangedEvent = async (
    accountGroupsChanged: AccountGroupsChanged,
    authStore: AccountCapabilityAuthStore,
    scope: { accountOnly: boolean },
    addNotification?: (notification: Notification) => void,
): Promise<void> => {
    const previousCanBeSuperuser = authStore.canBeSuperuser;
    const previousCanBeConfigAdmin = authStore.canBeConfigAdmin;

    const capabilitiesChanged =
        previousCanBeSuperuser !== accountGroupsChanged.canBeSuperuser ||
        previousCanBeConfigAdmin !== accountGroupsChanged.canBeConfigAdmin;
    if (!capabilitiesChanged) {
        authStore.setCanBeSuperuser(accountGroupsChanged.canBeSuperuser);
        return;
    }

    // Keep async-data keys pinned while these live permission changes are
    // reconciled with the current route.
    authStore.beginQueryTransition();
    try {
        authStore.setCanBeSuperuser(accountGroupsChanged.canBeSuperuser);
        authStore.setAccountCanBeConfigAdmin(accountGroupsChanged.canBeConfigAdmin);

        if (!scope.accountOnly) {
            logger.info('User capabilities changed, forcing a choose character refresh');
            await authStore.refreshCharacterSession();
        }

        if (addNotification) await revalidateCurrentRoutePermission(addNotification);
    } finally {
        // revalidateCurrentRoutePermission awaits its redirect, so publishing
        // here cannot refetch the page from which access was revoked.
        authStore.commitQueryContext();
    }
};

export const useNotificationsStore = defineStore(
    'notifications',
    () => {
        /**
         * Indicates whether the user has enabled Do Not Disturb mode.
         */
        const doNotDisturb = ref<boolean>(false);
        const accountNotificationSettingsLoaded = ref(false);
        const accountNotificationSettingsSaving = ref(false);
        const discordDoNotDisturb = ref(false);
        const discordNotificationsOptIn = ref(false);
        let accountSettingsRevision = -1;
        let accountSettingsAccountId: number | null = null;
        let accountSettingsInitialized = false;

        function selectAccountSettingsScope(accountId: number | null): void {
            if (accountSettingsAccountId === accountId) return;
            accountSettingsAccountId = accountId;
            accountSettingsRevision = -1;
            accountSettingsInitialized = false;
            accountNotificationSettingsLoaded.value = false;
            doNotDisturb.value = false;
            discordDoNotDisturb.value = false;
            discordNotificationsOptIn.value = false;
        }

        function applyAccountNotificationSettings(settings: AccountNotificationSettings, accountId: number): void {
            if (!shouldApplyAccountSettings(accountSettingsAccountId, accountId, accountSettingsRevision, settings.revision))
                return;
            const changed = shouldAnnounceBrowserDND(accountSettingsInitialized, doNotDisturb.value, settings.browserDnd);
            accountSettingsRevision = settings.revision;
            doNotDisturb.value = settings.browserDnd;
            discordDoNotDisturb.value = settings.discordDnd;
            discordNotificationsOptIn.value = settings.discordOptIn;
            accountNotificationSettingsLoaded.value = true;
            accountSettingsInitialized = true;
            if (changed)
                add({
                    title: {
                        key: settings.browserDnd
                            ? 'components.notifications.dnd_enabled'
                            : 'components.notifications.dnd_disabled',
                    },
                    description: '',
                    type: NotificationType.INFO,
                    duration: 2500,
                });
        }

        async function loadAccountNotificationSettings(): Promise<void> {
            const accountId = useAuthStore().accountId;
            if (!accountId || (accountSettingsAccountId === accountId && accountNotificationSettingsLoaded.value)) return;
            selectAccountSettingsScope(accountId);
            try {
                const client = await getNotificationsNotificationsClient();
                const { response } = await client.getAccountNotificationSettings({});
                if (!response.settings) throw new Error('Missing account notification settings');
                if (useAuthStore().accountId === accountId) applyAccountNotificationSettings(response.settings, accountId);
            } catch (e) {
                logger.warn('Failed to load account notification settings', e);
            }
        }

        async function setDoNotDisturb(value: boolean): Promise<void> {
            const accountId = useAuthStore().accountId;
            if (!accountId || !accountNotificationSettingsLoaded.value || accountNotificationSettingsSaving.value) return;
            accountNotificationSettingsSaving.value = true;
            try {
                const client = await getNotificationsNotificationsClient();
                if (useAuthStore().accountId !== accountId) return;
                const { response } = await client.updateAccountNotificationSettings({ browserDnd: value });
                if (useAuthStore().accountId === accountId && response.settings)
                    applyAccountNotificationSettings(response.settings, accountId);
            } catch (e) {
                handleGRPCError(e as RpcError);
            } finally {
                accountNotificationSettingsSaving.value = false;
            }
        }

        /**
         * List of notifications currently displayed to the user.
         */
        const notifications = ref<Notification[]>([]);

        /**
         * Count of unread notifications.
         */
        const notificationCount = ref<number>(0);

        /**
         * Controller to manage the abort signal for the notification stream.
         */
        const abort = ref<AbortController | undefined>(undefined);

        /**
         * Indicates whether the notification stream is ready.
         */
        const ready = ref<boolean>(false);

        /**
         * Indicates whether the notification stream is reconnecting.
         */
        const reconnecting = ref<boolean>(false);

        /**
         * Time in seconds for the next reconnect attempt.
         */
        const reconnectBackoffTime = ref<number>(0);

        /**
         * ID of the dismissed banner message, if any.
         */
        const dismissedBannerMessageID = ref<string | undefined>();

        const notificationSound = useSounds('notification');

        /**
         * Removes a notification by its ID.
         * @param notId - The ID of the notification to remove.
         */
        const remove = (notId: number): void => {
            notifications.value = notifications.value.filter((n) => n.id !== notId);
        };

        /**
         * Adds a new notification to the list.
         * @param notification - The notification to add.
         */
        const add = (
            notification: Partial<Omit<Notification, 'title' | 'description'>> & Pick<Notification, 'title' | 'description'>,
        ): void => {
            if (notification.duration === undefined) notification.duration = useAppConfig().timeouts.notification;
            if (notification.id === undefined) notification.id = Date.now() + Math.floor(Math.random() * 1000);
            if (notification.type === undefined) notification.type = NotificationType.INFO;
            if (notification.category === undefined) notification.category = NotificationCategory.GENERAL;
            if (notification.actions === undefined) notification.actions = [];

            notifications.value.push(notification);
            notificationToastEvents.emit('add', notification);
        };

        /**
         * Resets the notification data, clearing the list and count.
         */
        const reset = (): void => {
            notificationCount.value = 0;
            notifications.value = [];
            selectAccountSettingsScope(null);
            useNotificationCenterStore().reset();
        };

        // Stream
        let currentStream: DuplexStreamingCall<StreamRequest, StreamResponse> | undefined = undefined;

        /**
         * Handles the refresh token event by refreshing the user's token.
         * @param authStore - The authentication store instance.
         */
        const handleRefreshTokenEvent = async (
            authStore: ReturnType<typeof useAuthStore>,
            scope: StreamScope,
        ): Promise<void> => {
            if (!hasCharScope(scope)) return;

            logger.info('Refreshing token...');
            authStore.beginQueryTransition();
            try {
                await refreshTokenForCurrentWorkContext(authStore);
                await revalidateCurrentRoutePermission(add);
            } finally {
                authStore.commitQueryContext();
            }
        };

        /**
         * Handles a notification event by processing and adding it to the notifications list.
         * @param n - The notification data from the server.
         * @param calendarStore - The calendar store instance for handling calendar-related notifications.
         */
        const handleNotificationEvent = (n: ProtoNotification, calendarStore: ReturnType<typeof useCalendarStore>): void => {
            // A durable notification belongs in the inbox even if the user has
            // muted transient delivery through Do Not Disturb.
            if (n.id > 0) {
                useNotificationCenterStore().notifyNewNotification();
                useFaviconBlip();
            }

            if (doNotDisturb.value) return;

            // Sound and toast are deliberately independent delivery channels.
            // A user may opt into an audible cue without a visual toast.
            if (n.delivery?.soundEnabled !== false) {
                notificationSound.play();
            }

            if (n.delivery?.toastEnabled === false) return;

            const nType = n.type !== NotificationType.UNSPECIFIED ? n.type : NotificationType.INFO;

            if (!n.title || !n.content) return;

            const not: Notification = {
                title: n.title,
                description: n.content,
                type: nType,
                category: n.category,
                data: n.data,
                actions: [],
            };

            if (n.data?.link !== undefined) {
                not.actions?.push({
                    label: { key: 'common.click_here', parameters: {} },
                    to: n.data.link.to,
                    external: n.data.link.external,
                });
            }

            if (n.category === NotificationCategory.CALENDAR) {
                if (n.data?.calendar !== undefined) {
                    try {
                        if (n.data.calendar.calendarId !== undefined) {
                            calendarStore.getCalendar({ calendarId: n.data.calendar.calendarId });
                        } else if (n.data.calendar.calendarEntryId !== undefined) {
                            calendarStore.getCalendarEntry({ entryId: n.data.calendar.calendarEntryId });
                        }
                    } catch (e) {
                        logger.warn('Error retrieving calendar notification data:', e);
                    }
                }
            }

            add(not);
        };

        /**
         * Handles the user info changed event by updating the active character's job information.
         * @param userInfoChanged - The user info change data from the server.
         */
        const handleUserInfoChangedEvent = async (
            userInfoChanged: UserInfoChanged,
            authStore: ReturnType<typeof useAuthStore>,
            scope: StreamScope,
        ): Promise<void> => {
            if (!hasCharScope(scope)) return;

            const streamActiveChar = scope.activeChar;
            const primaryJob = streamActiveChar.jobs?.find((job) => job.isPrimary)?.job;

            // A primary-job update must not briefly replace this tab's selected
            // secondary context. The refresh below returns the same secondary
            // context when it remains valid, or the new primary one otherwise.
            if (!authStore.isSuperuser && primaryJob && streamActiveChar.job !== primaryJob) {
                await authStore.refreshSessionJob();
                return;
            }

            const jobChanged = streamActiveChar.job != userInfoChanged.newJob;
            const jobGradeChanged = streamActiveChar.jobGrade !== userInfoChanged.newJobGrade;

            if (jobChanged || jobGradeChanged) {
                const fallbackJobLabel = streamActiveChar.jobLabel ?? streamActiveChar.job;
                const nextJob = userInfoChanged.newJobLabel ?? userInfoChanged.newJob ?? fallbackJobLabel;
                const fallbackJobGrade = streamActiveChar.jobGradeLabel ?? `${streamActiveChar.jobGrade ?? ''}`;
                const nextJobGrade =
                    userInfoChanged.newJobGradeLabel ??
                    (userInfoChanged.newJobGrade !== undefined ? `${userInfoChanged.newJobGrade}` : fallbackJobGrade);

                add({
                    title: { key: 'notifications.system.user_job_changed.title', parameters: {} },
                    description: {
                        key: 'notifications.system.user_job_changed.content',
                        parameters: {
                            job: nextJob ?? '',
                            grade: nextJobGrade,
                        },
                    },
                });
            }

            if (userInfoChanged.newJob) streamActiveChar.job = userInfoChanged.newJob;
            if (userInfoChanged.newJobLabel) streamActiveChar.jobLabel = userInfoChanged.newJobLabel;
            if (userInfoChanged.newJobGrade !== undefined) streamActiveChar.jobGrade = userInfoChanged.newJobGrade;
            if (userInfoChanged.newJobGradeLabel) streamActiveChar.jobGradeLabel = userInfoChanged.newJobGradeLabel;

            if (authStore.isSuperuser) {
                await handleRefreshTokenEvent(authStore, scope);
            } else {
                await authStore.refreshSessionJob();
            }
        };

        /**
         * Handles a user event by delegating to the appropriate handler based on the event type.
         * @param resp - The stream response containing the user event data.
         * @param authStore - The authentication store instance.
         */
        const handleUserEvent = async (
            resp: StreamResponse,
            authStore: ReturnType<typeof useAuthStore>,
            scope: StreamScope,
        ): Promise<void> => {
            if (resp.data.oneofKind !== 'userEvent') return;

            const userEvent = resp.data.userEvent;

            if (userEvent.data.oneofKind === 'refreshToken') {
                await handleRefreshTokenEvent(authStore, scope);
            } else if (userEvent.data.oneofKind === 'notification') {
                const calendarStore = useCalendarStore();
                handleNotificationEvent(userEvent.data.notification, calendarStore);
            } else if (userEvent.data.oneofKind === 'notificationsReadCount') {
                // notificationCount on StreamResponse is the authoritative
                // total. This event contains only the delta used by the
                // server to update other active streams.
            } else if (userEvent.data.oneofKind === 'notificationsUnreadCount') {
                // notificationCount on StreamResponse is the authoritative
                // total after a notification-state mutation.
            } else if (userEvent.data.oneofKind === 'userInfoChanged') {
                await handleUserInfoChangedEvent(userEvent.data.userInfoChanged, authStore, scope);
            } else if (userEvent.data.oneofKind === 'workContextJobsChanged') {
                if (hasCharScope(scope) && !authStore.isSuperuser) {
                    await authStore.refreshSessionJob();
                }
            } else if (userEvent.data.oneofKind === 'accountGroupsChanged') {
                await handleAccountGroupsChangedEvent(userEvent.data.accountGroupsChanged, authStore, scope, add);
            } else {
                logger.warn('Unknown userEvent data received - oneofKind:', userEvent.data.oneofKind, userEvent.data);
            }
        };

        /**
         * Sets the ready state of the notification stream.
         * @param isReady - Whether the stream is ready.
         */
        const setStreamReadyState = (isReady: boolean): void => {
            ready.value = isReady;
            notificationsEvents.emit('ready', isReady);
        };

        /**
         * Starts the notification stream.
         */
        const startStream = async (): Promise<void> => {
            if (abort.value !== undefined) return;

            logger.debug('Starting Stream');
            reconnecting.value = true;

            // Reserve the stream slot before awaiting client creation so concurrent
            // callers cannot start duplicate streams.
            const streamAbort = new AbortController();
            abort.value = streamAbort;

            const authStore = useAuthStore();
            const scopeAccountId = authStore.accountId;
            selectAccountSettingsScope(scopeAccountId);
            // Live events wait for a fresh snapshot below. Keep known settings
            // available to the toggle while the stream reconnects.
            const { activeChar, can } = useAuth();
            const scope: StreamScope = {
                activeChar: activeChar.value,
                accountOnly: activeChar.value === null,
                canListEmails: can('mailer.MailerService/ListEmails').value,
            };

            const mailerStore = useMailerStore();

            try {
                const notificationsNotificationsClient = await getNotificationsNotificationsClient();
                if (abort.value !== streamAbort || streamAbort.signal.aborted) return;

                currentStream = notificationsNotificationsClient.stream({ abort: streamAbort.signal });
                let receivedFirstResponse = false;

                for await (const resp of currentStream.responses) {
                    if (!receivedFirstResponse) {
                        receivedFirstResponse = true;
                        if (!scopeAccountId) throw new Error('Notification stream has no account');
                        const { response } = await notificationsNotificationsClient.getAccountNotificationSettings(
                            {},
                            { abort: streamAbort.signal },
                        );
                        if (abort.value !== streamAbort || streamAbort.signal.aborted || authStore.accountId !== scopeAccountId)
                            return;
                        if (!response.settings) throw new Error('Missing account notification settings');
                        applyAccountNotificationSettings(response.settings, scopeAccountId);
                        reconnectBackoffTime.value = 0;
                        setStreamReadyState(true);
                        logger.debug('Notification stream is ready');
                    }

                    notificationCount.value = resp.notificationCount;
                    useNotificationCenterStore().setUnreadCount(resp.notificationCount);

                    if (!resp || !resp.data || resp.data.oneofKind === undefined) continue;

                    if (resp.data.oneofKind === 'accountEvent') {
                        if (
                            scopeAccountId &&
                            authStore.accountId === scopeAccountId &&
                            resp.data.accountEvent.notificationSettings
                        ) {
                            applyAccountNotificationSettings(resp.data.accountEvent.notificationSettings, scopeAccountId);
                        }
                    } else if (resp.data.oneofKind === 'userEvent') {
                        await handleUserEvent(resp, authStore, scope);
                    } else if (resp.data.oneofKind === 'jobEvent') {
                        if (!hasCharScope(scope)) continue;

                        if (resp.data.jobEvent.data.oneofKind === 'jobProps') {
                            // Check that the job props are for the active character's job
                            if (
                                !resp.data.jobEvent.data.jobProps ||
                                (scope.activeChar.job && resp.data.jobEvent.data.jobProps.job !== scope.activeChar.job)
                            )
                                continue;

                            authStore.setJobProps(resp.data.jobEvent.data.jobProps);
                        } else {
                            logger.warn('Unknown jobEvent data received - oneofKind:', resp.data.oneofKind, resp.data);
                        }
                    } else if (resp.data.oneofKind === 'jobGradeEvent') {
                        if (!hasCharScope(scope)) continue;

                        if (resp.data.jobGradeEvent.data.oneofKind === 'refreshToken') {
                            await handleRefreshTokenEvent(authStore, scope);
                        } else {
                            logger.warn(
                                'Unknown jobGradeEvent event data received - oneofKind:',
                                resp.data.oneofKind,
                                resp.data,
                            );
                        }
                    } else if (resp.data.oneofKind === 'systemEvent') {
                        if (resp.data.systemEvent.data.oneofKind === 'clientConfig') {
                            logger.info('Client config update received');
                            const { $applyClientConfig } = useNuxtApp();
                            $applyClientConfig(resp.data.systemEvent.data.clientConfig);
                        } else if (resp.data.systemEvent.data.oneofKind === 'lawsChanged') {
                            logger.info('Law books/Laws changed, invalidating cache');
                            useLawBookCacheStore().invalidate();
                        } else {
                            logger.warn('Unknown systemEvent event data received - oneofKind:', resp.data.oneofKind, resp.data);
                        }
                    } else if (resp.data.oneofKind === 'objectEvent') {
                        if (!hasCharScope(scope)) continue;

                        const event = resp.data.objectEvent;

                        notificationsEvents.emit(event.type, event);
                    } else if (resp.data.oneofKind === 'mailerEvent') {
                        if (!hasCharScope(scope)) continue;

                        if (scope.canListEmails) mailerStore.handleEvent(resp.data.mailerEvent);
                    }

                    if (resp.restart) {
                        logger.debug('Server requested stream to be restarted');
                        reconnectBackoffTime.value = 0;
                        useGRPCWebsocketTransport().close();
                        await restartStream();
                        return;
                    }
                }

                if (shouldRestartNotificationStream(abort.value, streamAbort) && reconnecting.value) {
                    await restartStream();
                }
            } catch (e) {
                const error = e as RpcError;
                if (error.code !== 'CANCELLED' && error.code !== 'ABORTED') {
                    logger.debug('Stream failed', error.code, error.message, error.cause);
                    if (error.message.includes('ErrCharLock')) {
                        handleGRPCError(error);
                    }
                }

                if (shouldRestartNotificationStream(abort.value, streamAbort)) {
                    await restartStream();
                }
            } finally {
                if (abort.value === streamAbort) {
                    setStreamReadyState(false);
                    abort.value = undefined;
                }
                logger.debug('Stream ended');
            }
        };

        /**
         * Stops the notification stream.
         * @param end - Whether to end the stream completely.
         */
        const stopStream = async (end?: boolean): Promise<void> => {
            if (!abort.value) {
                currentStream = undefined;
                return;
            }
            logger.debug('Stopping Stream');

            if (end) {
                reconnecting.value = false;
                reconnectBackoffTime.value = 0;
            } else {
                reconnecting.value = true;
            }

            setStreamReadyState(false);
            abort.value?.abort();
            abort.value = undefined;
            currentStream = undefined;
        };

        /**
         * Restarts the notification stream.
         */
        const restartStream = async (): Promise<void> => {
            if (!reconnecting.value) {
                logger.debug('Reconnect is disabled, not restarting stream');
                return;
            }

            reconnecting.value = true;

            if (!abort.value || abort.value?.signal?.aborted) return;

            if (reconnectBackoffTime.value > maxBackoffTime) {
                reconnectBackoffTime.value = initialReconnectBackoffTime;
            } else {
                reconnectBackoffTime.value += initialReconnectBackoffTime;
            }

            logger.debug('Restart back off time in', reconnectBackoffTime.value, 'seconds');
            await stopStream();

            useTimeoutFn(async () => {
                if (reconnecting.value) startStream();
            }, reconnectBackoffTime.value * 1000);
        };

        /**
         * Marks notifications as read.
         * @param req - The request containing notification IDs to mark as read.
         */
        const markNotifications = async (req: MarkNotificationsRequest): Promise<void> => {
            const notificationsNotificationsClient = await getNotificationsNotificationsClient();

            try {
                const { response } = await notificationsNotificationsClient.markNotifications(req);
                notificationCount.value = response.unreadCount;
                useNotificationCenterStore().setUnreadCount(response.unreadCount);
            } catch (e) {
                handleGRPCError(e as RpcError);
                throw e;
            }
        };

        /**
         * Sends a client view event.
         * @param viewType - The type of the object view.
         * @param id - The ID of the object (optional).
         */
        const sendClientView = async (viewType: ObjectType, id?: number): Promise<void> => {
            const { activeChar } = useAuth();
            if (!activeChar.value) return;

            logger.debug('Sending client view', viewType, id, currentStream !== undefined);
            try {
                await currentStream?.requests.send({
                    data: {
                        oneofKind: 'clientview',
                        clientview: {
                            type: viewType,
                            id: id,
                        },
                    },
                });
            } catch (e) {
                logger.error('Failed to send client view', e);
                // Ignore any errors here, as this is just a client-side view
            }
        };

        /**
         * Registers a callback for client update events.
         * @param objType - The type of the object.
         * @param callback - The callback function to execute on update.
         */
        const onClientUpdate = (objType: ObjectType, callback: (event: ObjectEvent) => void): void => {
            notificationsEvents.on(objType, callback);
        };

        /**
         * Unregisters a callback for client update events.
         * @param objType - The type of the object.
         * @param callback - The callback function to remove.
         */
        const offClientUpdate = (objType: ObjectType, callback: (event: ObjectEvent) => void): void => {
            notificationsEvents.off(objType, callback);
        };

        return {
            doNotDisturb,
            accountNotificationSettingsLoaded,
            accountNotificationSettingsSaving,
            discordDoNotDisturb,
            discordNotificationsOptIn,
            loadAccountNotificationSettings,
            setDoNotDisturb,
            notifications,
            notificationCount,
            abort,
            ready,
            reconnecting,
            reconnectBackoffTime,

            dismissedBannerMessageID,

            remove,
            add,
            reset,
            startStream,
            stopStream,
            restartStream,
            markNotifications,
            sendClientView,
            onClientUpdate,
            offClientUpdate,
        };
    },
    {
        persist: {
            pick: ['dismissedBannerMessageID'],
        },
    },
);

if (import.meta.hot) {
    import.meta.hot.accept(acceptHMRUpdate(useNotificationsStore, import.meta.hot));
}
