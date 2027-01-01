<script lang="ts" setup>
import { isToday, parse } from 'date-fns';
import SelfServiceAbsenceDateModal from '~/components/jobs/colleagues/SelfServiceAbsenceDateModal.vue';
import SelfServiceAvatarModal from '~/components/jobs/colleagues/SelfServiceAvatarModal.vue';
import { getJobsColleaguesClient } from '~~/gen/ts/clients';

const overlay = useOverlay();

const { can, activeChar } = useAuth();

const jobsColleaguesClient = await getJobsColleaguesClient();

const { data: colleagueSelf } = useAuthedLazyAsyncData('userState', 'jobs-selfcolleague', async ({ signal }) => {
    try {
        const call = jobsColleaguesClient.getSelf({}, { abort: signal });
        const { response } = await call;

        return response;
    } catch (e) {
        handleGRPCError(e as RpcError);
        throw e;
    }
});

let unmounted = false;
onBeforeUnmount(() => (unmounted = true));

onBeforeMount(async () => {
    if (!colleagueSelf.value?.colleague?.dateofbirth) return;

    const birthday = parse(colleagueSelf.value?.colleague?.dateofbirth, 'dd.MM.yyyy', new Date());
    birthday.setFullYear(new Date().getFullYear());

    if (isToday(birthday)) {
        const blast = await emojiBlasts({ emojis: ['🎂', '🎁', '🍰', '🎈', '🎉', '🥳', '🎊', '✨'] }, () => !unmounted);
        if (!blast) return;
        if (unmounted) {
            blast.cancel();
            return;
        }
        useTimeoutFn(blast.cancel, 5000);
    }
});

const selfServicePropsAbsenceDateModal = overlay.create(SelfServiceAbsenceDateModal);
const selfServicePropsAvatarModal = overlay.create(SelfServiceAvatarModal);
</script>

<template>
    <UCard class="flex-1">
        <template #header>
            <h3 class="text-lg font-semibold">{{ $t('components.jobs.self_service.title') }}</h3>
        </template>

        <div class="flex flex-initial flex-col items-center gap-1 md:flex-row">
            <UButton
                v-if="
                    colleagueSelf?.colleague &&
                    activeChar?.userId === colleagueSelf.colleague?.userId &&
                    can('jobs.ColleaguesService/SetColleagueProps').value
                "
                data-tour="jobs-self-service-absence"
                class="flex-1"
                block
                icon="i-mdi-island"
                :label="$t('components.jobs.self_service.set_absence_date')"
                @click="
                    selfServicePropsAbsenceDateModal.open({
                        userId: colleagueSelf.colleague.userId,
                        userProps: colleagueSelf.colleague.props,
                    })
                "
            />
            <UButton
                data-tour="jobs-self-service-avatar"
                class="flex-1"
                block
                icon="i-mdi-camera"
                :label="$t('components.jobs.self_service.set_profile_picture')"
                @click="selfServicePropsAvatarModal.open({})"
            />
        </div>
    </UCard>
</template>
