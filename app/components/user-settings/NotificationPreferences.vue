<script lang="ts" setup>
import { notificationCategoryToIcon } from '~/components/notifications/helpers';
import { getNotificationsNotificationsClient } from '~~/gen/ts/clients';
import {
    NotificationCategory,
    NotificationKind,
    type NotificationPreference,
} from '~~/gen/ts/resources/notifications/notifications';
import NotificationDeliverySettingsRow, {
    type NotificationDeliverySetting,
} from '~/components/user-settings/NotificationDeliverySettingsRow.vue';
import { notificationCategoryDefinitions, notificationKindDefinitions } from '~/components/notifications/definitions';

const { activeChar } = useAuth();

const { t } = useI18n();

const notificationDeliveryScopes = [
    { category: NotificationCategory.UNSPECIFIED, label: t('components.auth.user_settings.notification_delivery.all') },
    ...notificationCategoryDefinitions.map(({ category }) => ({
        category,
        label: t(`enums.notifications.NotificationCategory.${NotificationCategory[category]}`),
    })),
];

const notificationsClient = await getNotificationsNotificationsClient();

const pendingPreferenceScopes = ref<Set<string>>(new Set());

const { data: notificationPreferences } = useAuthedLazyAsyncData(
    'userState',
    'notification-preferences',
    async ({ signal }) => (await notificationsClient.getNotificationPreferences({}, { abort: signal })).response.preferences,
    {
        default: () => [],
        enabled: computed(() => activeChar.value !== null),
    },
);

function notificationPreference(
    category: NotificationCategory,
    kind = NotificationKind.UNSPECIFIED,
): NotificationPreference | undefined {
    return notificationPreferences.value.find((preference) => preference.category === category && preference.kind === kind);
}

function preferenceScopeKey(category: NotificationCategory, kind: NotificationKind): string {
    return `${category}:${kind}`;
}

function notificationKindsForCategory(category: NotificationCategory) {
    return notificationKindDefinitions.filter((definition) => definition.category === category);
}

function hasNotificationKinds(category: NotificationCategory): boolean {
    return notificationKindsForCategory(category).length > 0;
}

function deliverySetting(
    category: NotificationCategory,
    kind: NotificationKind,
    setting: NotificationDeliverySetting,
): boolean {
    return (
        notificationPreference(category, kind)?.[setting] ??
        notificationPreference(category)?.[setting] ??
        notificationPreference(NotificationCategory.UNSPECIFIED)?.[setting] ??
        true
    );
}

function isPreferencePending(category: NotificationCategory, kind = NotificationKind.UNSPECIFIED): boolean {
    return pendingPreferenceScopes.value.has(preferenceScopeKey(category, kind));
}

function deliverySettings(
    category: NotificationCategory,
    kind: NotificationKind,
): Record<NotificationDeliverySetting, boolean> {
    return {
        inboxEnabled: deliverySetting(category, kind, 'inboxEnabled'),
        toastEnabled: deliverySetting(category, kind, 'toastEnabled'),
        soundEnabled: deliverySetting(category, kind, 'soundEnabled'),
        discordEnabled: deliverySetting(category, kind, 'discordEnabled'),
    };
}

function supportsDiscord(category: NotificationCategory): boolean {
    return [
        NotificationCategory.UNSPECIFIED,
        NotificationCategory.CALENDAR,
        NotificationCategory.DOCUMENT,
        NotificationCategory.MAILER,
        NotificationCategory.JOBS,
        NotificationCategory.QUALIFICATIONS,
    ].includes(category);
}

function showDiscord(category: NotificationCategory): boolean {
    return ![NotificationCategory.GENERAL, NotificationCategory.DISPATCH, NotificationCategory.SYSTEM].includes(category);
}

async function updateDeliverySetting(
    category: NotificationCategory,
    kind: NotificationKind,
    setting: NotificationDeliverySetting,
    value: boolean,
): Promise<void> {
    if (isPreferencePending(category, kind)) return;

    pendingPreferenceScopes.value = new Set(pendingPreferenceScopes.value).add(preferenceScopeKey(category, kind));
    const current = notificationPreference(category, kind);
    const preference: NotificationPreference = { category, kind, ...current, [setting]: value };

    try {
        const { response } = await notificationsClient.updateNotificationPreference({ preference });
        notificationPreferences.value = response.preferences;
    } catch (e) {
        handleGRPCError(e as RpcError);
    } finally {
        const pending = new Set(pendingPreferenceScopes.value);
        pending.delete(preferenceScopeKey(category, kind));
        pendingPreferenceScopes.value = pending;
    }
}

async function resetDeliveryPreference(category: NotificationCategory, kind = NotificationKind.UNSPECIFIED): Promise<void> {
    if (isPreferencePending(category, kind)) return;

    pendingPreferenceScopes.value = new Set(pendingPreferenceScopes.value).add(preferenceScopeKey(category, kind));
    try {
        const { response } = await notificationsClient.updateNotificationPreference({
            preference: { category, kind },
            reset: true,
        });
        notificationPreferences.value = response.preferences;
    } catch (e) {
        handleGRPCError(e as RpcError);
    } finally {
        const pending = new Set(pendingPreferenceScopes.value);
        pending.delete(preferenceScopeKey(category, kind));
        pendingPreferenceScopes.value = pending;
    }
}
</script>

<template>
    <UPageCard
        v-if="activeChar"
        id="user-settings-notification-delivery"
        class="scroll-mt-24 transition-shadow target:ring-2 target:ring-primary"
        :title="$t('components.auth.user_settings.notification_delivery.title')"
        :description="$t('components.auth.user_settings.notification_delivery.description')"
    >
        <div class="space-y-2">
            <div v-for="scope in notificationDeliveryScopes" :key="scope.category" class="rounded-lg border border-default p-2">
                <UCollapsible
                    v-if="hasNotificationKinds(scope.category)"
                    class="w-full"
                    :unmount-on-hide="false"
                    :ui="{ root: 'w-full', content: 'w-full' }"
                >
                    <div class="grid gap-2 xl:grid-cols-[minmax(12rem,1fr)_minmax(32rem,2fr)] xl:items-center">
                        <div class="flex h-5 items-center gap-1.5">
                            <UIcon :name="notificationCategoryToIcon(scope.category)" class="size-5 text-muted" />

                            <UButton
                                class="group h-5 min-w-0 flex-1 justify-start px-0 py-0 text-base"
                                color="neutral"
                                variant="link"
                                trailing-icon="i-mdi-chevron-down"
                                :label="scope.label"
                                :ui="{
                                    label: 'font-medium truncate text-highlighted',
                                    trailingIcon: 'size-4 group-data-[state=open]:rotate-180 transition-transform duration-200',
                                }"
                            />
                        </div>

                        <NotificationDeliverySettingsRow
                            :settings="deliverySettings(scope.category, NotificationKind.UNSPECIFIED)"
                            :pending="isPreferencePending(scope.category)"
                            :discord-supported="supportsDiscord(scope.category)"
                            :show-discord="showDiscord(scope.category)"
                            :can-reset="notificationPreference(scope.category) !== undefined"
                            @update="
                                (setting, value) =>
                                    updateDeliverySetting(scope.category, NotificationKind.UNSPECIFIED, setting, value)
                            "
                            @reset="resetDeliveryPreference(scope.category)"
                        />
                    </div>

                    <template #content>
                        <div class="mt-2 w-full space-y-2 border-t border-default pt-2">
                            <NotificationDeliverySettingsRow
                                v-for="definition in notificationKindsForCategory(scope.category)"
                                :key="definition.kind"
                                :label="$t(`enums.notifications.NotificationKind.${NotificationKind[definition.kind]}`)"
                                :settings="deliverySettings(scope.category, definition.kind)"
                                :pending="isPreferencePending(scope.category, definition.kind)"
                                :discord-supported="supportsDiscord(scope.category)"
                                :show-discord="showDiscord(scope.category)"
                                :can-reset="notificationPreference(scope.category, definition.kind) !== undefined"
                                @update="
                                    (setting, value) => updateDeliverySetting(scope.category, definition.kind, setting, value)
                                "
                                @reset="resetDeliveryPreference(scope.category, definition.kind)"
                            />
                        </div>
                    </template>
                </UCollapsible>

                <div v-else class="grid gap-2 xl:grid-cols-[minmax(12rem,1fr)_minmax(32rem,2fr)] xl:items-center">
                    <div class="flex h-5 items-center gap-2">
                        <UIcon :name="notificationCategoryToIcon(scope.category)" class="size-5 text-muted" />
                        <span class="font-medium">{{ scope.label }}</span>
                    </div>

                    <NotificationDeliverySettingsRow
                        :settings="deliverySettings(scope.category, NotificationKind.UNSPECIFIED)"
                        :pending="isPreferencePending(scope.category)"
                        :discord-supported="supportsDiscord(scope.category)"
                        :show-discord="showDiscord(scope.category)"
                        :can-reset="notificationPreference(scope.category) !== undefined"
                        @update="
                            (setting, value) =>
                                updateDeliverySetting(scope.category, NotificationKind.UNSPECIFIED, setting, value)
                        "
                        @reset="resetDeliveryPreference(scope.category)"
                    />
                </div>
            </div>
        </div>
        <UAlert
            class="mt-4"
            color="info"
            variant="subtle"
            icon="i-mdi-information-outline"
            :title="$t('components.auth.user_settings.notification_delivery.explanation_title')"
        >
            <template #description>
                <ul class="list-disc space-y-1 pl-4">
                    <li v-for="channel in ['inbox', 'toast', 'sound', 'discord']" :key="channel">
                        <strong>{{ $t(`components.auth.user_settings.notification_delivery.${channel}`) }}:</strong>
                        {{ $t(`components.auth.user_settings.notification_delivery.explanation_${channel}`) }}
                    </li>
                </ul>
                <p class="mt-2">{{ $t('components.auth.user_settings.notification_delivery.explanation_independent') }}</p>
            </template>
        </UAlert>
    </UPageCard>
</template>
