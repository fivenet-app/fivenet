<script lang="ts" setup>
import type { ButtonProps } from '@nuxt/ui';
import PhoneNumberBlock from '~/components/partials/citizens/PhoneNumberBlock.vue';
import { hexToRgb, isColorBright, rgbBlack } from '~/utils/color';
import { useCentrumStore } from '~/stores/centrum';
import type { DispatchAssignment } from '~~/gen/ts/resources/centrum/dispatches/dispatches';
import { StatusUnit, type Unit } from '~~/gen/ts/resources/centrum/units/units';
import { defaultUnitIcon, unitStatusToBGColor, unitStatusToIcon } from '../helpers';

const centrumStore = useCentrumStore();
const { timeCorrection } = storeToRefs(centrumStore);
const now = useMinuteClock();
const formatTimeAgo = useLocaleTimeAgoFormatter();

const props = withDefaults(
    defineProps<{
        unitId?: number | undefined;
        unit?: Unit | undefined;
        initialsOnly?: boolean;
        assignment?: DispatchAssignment;
        showIcon?: boolean;
        size?: ButtonProps['size'];
    }>(),
    {
        unitId: undefined,
        unit: undefined,
        initialsOnly: false,
        assignment: undefined,
        showIcon: false,
        size: 'xs',
    },
);

const unit = computed(() =>
    props.unit && props.unit.id !== 0 ? props.unit : props.unitId ? centrumStore.units.get(props.unitId) : undefined,
);

const unitStatusColor = computed(() => unitStatusToBGColor(props.unit?.status?.status));
const unitTriggerTextColor = computed(() => {
    if (!unit.value?.color) return undefined;

    return isColorBright(hexToRgb(unit.value.color, rgbBlack)!) ? '#000000' : '#ffffff';
});
const unitTriggerTextClass = computed(() => {
    if (!unitTriggerTextColor.value) return undefined;

    return unitTriggerTextColor.value === '#000000' ? 'text-black!' : 'text-white!';
});
const unitTriggerStyle = computed(() =>
    unit.value?.color
        ? {
              backgroundColor: unit.value.color,
              borderColor: unitTriggerTextColor.value,
          }
        : undefined,
);
</script>

<template>
    <template v-if="!unit">
        <span class="inline-flex items-center">
            <slot name="before" />
            <span>{{ $t('common.na') }}</span>
        </span>
    </template>

    <UPopover v-else>
        <UButton
            class="inline-flex items-center gap-1 p-0.5 px-1"
            :class="unitTriggerTextClass"
            :size="props.size"
            :style="unitTriggerStyle"
        >
            <slot name="before" />

            <UIcon
                v-if="showIcon && unit.icon && convertComponentIconNameToDynamic(unit.icon) !== defaultUnitIcon"
                class="size-3 text-inherit"
                :name="convertComponentIconNameToDynamic(unit.icon)"
            />

            <span>
                <template v-if="!initialsOnly"> {{ unit.name }} ({{ unit.initials }}) </template>
                <template v-else>
                    {{ unit.initials }}
                </template>
            </span>

            <UIcon v-if="assignment?.expiresAt" class="size-4 text-amber-600" name="i-mdi-timer" />
        </UButton>

        <template #content>
            <div class="flex min-w-48 flex-col gap-2 p-4">
                <p class="text-base leading-none font-semibold">
                    <UIcon
                        v-if="showIcon && unit.icon && convertComponentIconNameToDynamic(unit.icon) !== defaultUnitIcon"
                        class="size-4!"
                        :name="convertComponentIconNameToDynamic(unit.icon)"
                        :style="{ color: unit.color || 'currentColor' }"
                    />

                    {{ unit.name }} ({{ unit.initials }})
                </p>

                <p v-if="unit.jobLabel" class="text-base leading-none font-semibold">({{ unit.jobLabel }})</p>

                <UBadge
                    class="rounded-sm font-semibold shadow-xs"
                    :class="unitStatusColor"
                    :icon="unitStatusToIcon(unit.status?.status)"
                    size="sm"
                    :label="$t(`enums.centrum.StatusUnit.${StatusUnit[unit.status?.status ?? 0]}`)"
                />

                <p v-if="assignment?.expiresAt" class="inline-flex items-center gap-1 text-sm font-normal">
                    <UIcon class="size-4 text-amber-600" name="i-mdi-timer" />
                    {{ formatTimeAgo(toDate(assignment?.expiresAt, timeCorrection), { showSecond: true }, now) }}
                </p>

                <div class="text-highlighted">
                    <p class="text-sm leading-none font-medium">
                        {{ $t('common.members') }}
                    </p>

                    <template v-if="unit.users.length === 0">
                        <p class="text-xs font-normal">
                            {{ $t('common.member', 0) }}
                        </p>
                    </template>
                    <ul v-else class="inline-flex flex-col text-xs font-normal">
                        <li v-for="user in unit.users" :key="user.userId" class="inline-flex items-center gap-1">
                            <span>{{ user.user?.firstname }} {{ user.user?.lastname }}</span>
                            <PhoneNumberBlock :number="user.user?.phoneNumber" hide-number />
                        </li>
                    </ul>
                </div>
            </div>
        </template>
    </UPopover>
</template>
