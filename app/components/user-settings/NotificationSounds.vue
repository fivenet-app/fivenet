<script lang="ts" setup>
import type { SelectMenuItem } from '@nuxt/ui';
import {
    deleteCustomSound,
    getCustomSounds,
    MAX_CUSTOM_SOUNDS,
    putCustomSound,
    useSounds,
    validateCustomSound,
    type CustomSound,
    type NotificationSound,
    type SoundKeys,
} from '~/composables/useSounds';
import { NotificationType } from '~~/gen/ts/resources/notifications/notifications';

const settingsStore = useSettingsStore();
const { audio } = storeToRefs(settingsStore);
const { t } = useI18n();

const notifications = useNotificationsStore();

function notifySoundUpdate(success: boolean, invalid = false): void {
    const key = success ? 'success' : invalid ? 'invalid' : 'failed';
    notifications.add({
        title: { key: `components.auth.user_settings.sounds.custom_sound_${key}.title`, parameters: {} },
        description: { key: `components.auth.user_settings.sounds.custom_sound_${key}.content`, parameters: {} },
        type: success ? NotificationType.SUCCESS : NotificationType.ERROR,
    });
}

async function updateSound(key: SoundKeys, value: NotificationSound): Promise<void> {
    if (value.value === 'custom' && !value.custom) {
        await uploadCustomSound(key);
        return;
    }

    try {
        audio.value.sounds[key] = value;
        notifySoundUpdate(true);
    } catch {
        notifySoundUpdate(false);
    }
}

async function uploadCustomSound(key: SoundKeys): Promise<void> {
    const input = document.createElement('input');
    input.type = 'file';
    input.accept = 'audio/mpeg,audio/mp3,audio/ogg,audio/wav,audio/x-wav,audio/aac';

    input.onchange = async (event) => {
        const file = (event.target as HTMLInputElement).files?.[0];
        if (file) {
            try {
                await validateCustomSound(file);
            } catch {
                notifySoundUpdate(false, true);
                return;
            }

            try {
                const sound = await putCustomSound(file);
                customSounds.value = [...customSounds.value, sound];
                audio.value.sounds[key] = { value: 'custom', custom: sound.id };
                notifySoundUpdate(true);
            } catch {
                notifySoundUpdate(false);
            }
        }
    };

    input.click();
}

const customSounds = ref<CustomSound[]>([]);
const customSoundsLoading = ref(true);

async function loadCustomSounds(): Promise<void> {
    try {
        customSounds.value = await getCustomSounds();
    } catch {
        customSounds.value = [];
    } finally {
        customSoundsLoading.value = false;
    }
}

async function removeCustomSound(sound: CustomSound): Promise<void> {
    try {
        await deleteCustomSound(sound.id);
        customSounds.value = customSounds.value.filter((item) => item.id !== sound.id);

        for (const key of Object.keys(audio.value.sounds) as SoundKeys[]) {
            if (audio.value.sounds[key]?.custom === sound.id) {
                audio.value.sounds[key] = { value: 'default' };
            }
        }
        notifySoundUpdate(true);
    } catch {
        notifySoundUpdate(false);
    }
}

onMounted(() => void loadCustomSounds());

function customSoundLabel(sound?: NotificationSound): string {
    if (!sound?.custom) return t('components.auth.user_settings.sounds.custom_sound');
    return customSounds.value.find((item) => item.id === sound.custom)?.filename ?? sound.custom;
}

const notificationSound = useSounds('notification');
const soundDefaultItem = computed(() => ({ label: t('common.default'), value: { value: 'default' } }));

const soundsBaseItems = computed<SelectMenuItem[]>(() => [
    { label: t('components.auth.user_settings.sounds.custom_sound'), value: { value: 'custom' } },
    ...customSounds.value.map((sound) => ({ label: sound.filename, value: { value: 'custom', custom: sound.id } })),
    { label: t('common.disabled'), value: { value: 'none' } },
]);

const sounds = computed<Array<Array<{ name: SoundKeys; label: string; items: SelectMenuItem[] }>>>(() => [
    [
        {
            name: 'notification',
            label: t('components.auth.user_settings.sounds.notification'),
            items: [soundDefaultItem.value, ...soundsBaseItems.value],
        },
    ],
    [
        {
            name: 'dispatch.attention',
            label: t('components.auth.user_settings.sounds.dispatch.attention'),
            items: [soundDefaultItem.value, ...soundsBaseItems.value],
        },
        {
            name: 'dispatch.dispatchSOS',
            label: t('components.auth.user_settings.sounds.dispatch.dispatch_sos'),
            items: [soundDefaultItem.value, ...soundsBaseItems.value],
        },
        {
            name: 'dispatch.dispatchAssigned',
            label: t('components.auth.user_settings.sounds.dispatch.dispatch_assigned'),
            items: [soundDefaultItem.value, ...soundsBaseItems.value],
        },
        {
            name: 'dispatch.dispatchCompleted',
            label: t('components.auth.user_settings.sounds.dispatch.dispatch_completed'),
            items: [soundDefaultItem.value, ...soundsBaseItems.value],
        },
    ],
]);
</script>

<template>
    <UPageCard
        id="user-settings-notification-volume"
        class="scroll-mt-24 transition-shadow target:ring-2 target:ring-primary"
        :description="$t('components.auth.user_settings.volumes.subtitle')"
        :ui="{ body: 'w-full', wrapper: 'w-full', title: 'flex w-full flex-row' }"
    >
        <template #title>
            <span class="flex-1">
                {{ $t('components.auth.user_settings.volumes.title') }}
            </span>

            <UButton icon="i-mdi-play" @click="notificationSound.play()" />
        </template>

        <UFormField
            class="grid grid-cols-2 items-center gap-2"
            name="notificationsVolume"
            :label="$t('components.auth.user_settings.volumes.notifications_volume')"
        >
            <USlider v-model="audio.notificationsVolume" :step="0.01" :min="0" :max="1" />
            <span> {{ audio.notificationsVolume <= 0 ? 0 : (audio.notificationsVolume * 100).toFixed(0) }}% </span>
        </UFormField>
    </UPageCard>

    <UPageCard
        id="user-settings-notification-sounds"
        class="scroll-mt-24 transition-shadow target:ring-2 target:ring-primary"
        :title="$t('components.auth.user_settings.sounds.title')"
        :description="$t('components.auth.user_settings.sounds.description')"
    >
        <template v-for="(category, idx) in sounds" :key="idx">
            <UFormField
                v-for="sound in category"
                :key="sound.label"
                class="grid grid-cols-2 items-center gap-2"
                :name="sound.name"
                :label="sound.label"
                :ui="{ container: 'flex flex-col gap-2' }"
            >
                <UFieldGroup>
                    <USelectMenu
                        class="w-full"
                        :model-value="audio.sounds[sound.name]"
                        value-key="value"
                        :items="sound.items"
                        :loading="customSoundsLoading"
                        :disabled="customSoundsLoading"
                        :ui="{ base: 'line-clamp-2' }"
                        @update:model-value="(value) => updateSound(sound.name, value)"
                    >
                        <template v-if="audio.sounds[sound.name]?.value === 'custom'" #default>
                            {{ customSoundLabel(audio.sounds[sound.name]) }}
                        </template>
                    </USelectMenu>

                    <UButton
                        :disabled="audio.sounds[sound.name]?.value === 'none'"
                        icon="i-mdi-play"
                        variant="outline"
                        @click="() => useSounds(sound.name).play()"
                    />
                </UFieldGroup>

                <UButton
                    v-if="audio.sounds[sound.name]?.value === 'custom'"
                    block
                    icon="i-mdi-upload"
                    variant="subtle"
                    :label="$t('components.auth.user_settings.sounds.select_custom_sound')"
                    :disabled="customSoundsLoading"
                    @click="() => uploadCustomSound(sound.name)"
                />
            </UFormField>

            <USeparator v-if="idx + 1 < sounds.length" class="my-2" />
        </template>

        <USeparator class="my-4" />

        <div class="space-y-2">
            <div class="flex items-center justify-between gap-2">
                <span class="font-medium">{{ $t('components.auth.user_settings.sounds.custom_sounds') }}</span>
                <span class="text-sm text-muted">{{ customSounds.length }}/{{ MAX_CUSTOM_SOUNDS }}</span>
            </div>

            <div v-if="customSounds.length" class="space-y-1">
                <div v-for="sound in customSounds" :key="sound.id" class="flex items-center justify-between gap-2">
                    <span class="min-w-0 truncate">{{ sound.filename }}</span>
                    <UButton
                        color="error"
                        icon="i-mdi-delete"
                        size="xs"
                        variant="ghost"
                        :aria-label="$t('components.auth.user_settings.sounds.delete_custom_sound')"
                        @click="removeCustomSound(sound)"
                    />
                </div>
            </div>
            <span v-else class="text-sm text-muted">{{ $t('components.auth.user_settings.sounds.no_custom_sounds') }}</span>
        </div>
    </UPageCard>
</template>
