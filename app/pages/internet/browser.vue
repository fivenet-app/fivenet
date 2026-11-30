<script lang="ts" setup>
import '~/assets/css/citynet.css';

useHead({ title: 'Internet' });
definePageMeta({ requiresAuth: true });

const route = useRoute();
const router = useRouter();

const sites = {
    citynet: { domain: 'citynet.gov.ls', kicker: 'A public service of your municipal network' },
    market: { domain: 'themarket.ls', kicker: 'No ratings. No algorithms. Just neighbors.' },
    chatter: { domain: 'chatter.ls', kicker: 'What is your corner of the city talking about?' },
} as const;

type SiteKey = keyof typeof sites;

const selected = computed<SiteKey>(() => (route.query.site in sites ? (route.query.site as SiteKey) : 'citynet'));
const site = computed(() => sites[selected.value]);
const address = ref(site.value.domain);
const addressError = ref<string>();

watch(site, (nextSite) => {
    address.value = nextSite.domain;
    addressError.value = undefined;
});

function resolveAddress(rawAddress: string): SiteKey | undefined {
    const hostname = rawAddress
        .trim()
        .toLowerCase()
        .replace(/^https?:\/\//, '')
        .replace(/^www\./, '')
        .split('/')[0];
    return Object.entries(sites).find(([, item]) => item.domain === hostname)?.[0] as SiteKey | undefined;
}

async function visit(rawAddress: string) {
    const nextSite = resolveAddress(rawAddress);
    if (!nextSite) {
        addressError.value = 'That address is not on the FiveNet internet yet.';
        return;
    }

    await router.replace({ query: { site: nextSite } });
}
</script>

<template>
    <UDashboardPanel id="internet" :ui="{ root: 'pb-(--page-content-bottom-offset)', body: 'p-0 sm:p-0 gap-0 sm:gap-0' }">
        <template #header>
            <UDashboardNavbar title="Internet">
                <template #leading><UDashboardSidebarCollapse /></template>
                <template #right><PartialsHelpButton /></template>
            </UDashboardNavbar>
            <UDashboardToolbar :ui="{ root: 'gap-2 overflow-x-visible' }">
                <UButton aria-label="Reload page" color="neutral" variant="ghost" icon="i-mdi-reload" />
                <form class="min-w-0 flex-1" @submit.prevent="visit(address)">
                    <UInput
                        v-model="address"
                        class="w-full"
                        icon="i-mdi-web"
                        placeholder="Enter an internet address"
                        autocomplete="off"
                    />
                </form>
                <UButton color="primary" label="Go" @click="visit(address)" />
            </UDashboardToolbar>
            <p v-if="addressError" class="border-b border-error/30 bg-error/10 px-4 py-2 text-sm text-error">
                {{ addressError }}
            </p>
        </template>
        <template #body>
            <div class="citynet min-h-full">
                <nav
                    class="border-b-2 border-[#172132] bg-[#172132] px-4 py-3 text-sm text-[#e9f4fb] sm:px-7"
                    aria-label="Suggested addresses"
                >
                    <span class="mr-3 font-mono text-xs text-[#a9d8ff]">QUICK VISITS</span>
                    <button
                        v-for="(item, key) in sites"
                        :key="key"
                        class="mr-4 font-mono underline decoration-[#f36936] decoration-2 underline-offset-4"
                        @click="visit(item.domain)"
                    >
                        {{ item.domain }}
                    </button>
                </nav>
                <main class="mx-auto max-w-[74rem] p-5 sm:p-8 lg:p-12">
                    <template v-if="selected === 'citynet'">
                        <p class="citynet__kicker">{{ site.kicker }}</p>
                        <h1 class="citynet__title">Good morning,<br /><span class="text-[#0767c9]">Los Santos.</span></h1>
                        <p class="citynet__lede">
                            The useful, odd, and occasionally urgent things happening around town. No account required. No
                            promises either.
                        </p>
                        <div class="citynet__panel mt-9 grid gap-0 md:grid-cols-3">
                            <article class="p-5 md:border-r-2 md:border-[#172132]">
                                <p class="citynet__kicker">City hall</p>
                                <h2 class="mt-1 text-xl font-bold">Promenade gets a second chance</h2>
                            </article>
                            <article class="p-5 md:border-r-2 md:border-[#172132]">
                                <p class="citynet__kicker">Community</p>
                                <h2 class="mt-1 text-xl font-bold">Found: a radio-loving parrot</h2>
                            </article>
                            <article class="p-5">
                                <p class="citynet__kicker">Weekend</p>
                                <h2 class="mt-1 text-xl font-bold">Night market returns</h2>
                            </article>
                        </div>
                    </template>
                    <template v-else-if="selected === 'market'">
                        <p class="citynet__kicker">{{ site.kicker }}</p>
                        <h1 class="citynet__title">The<br /><span class="text-[#0767c9]">Market.</span></h1>
                        <div class="citynet__panel mt-8 p-5">
                            <p class="citynet__pill inline-block">For sale</p>
                            <h2 class="mt-4 text-2xl font-bold">
                                Sun-faded 1987 sedan <span class="font-mono text-base">$1,800</span>
                            </h2>
                            <p class="citynet__muted mt-2">
                                Runs great. Door only opens from the inside, which builds character.
                            </p>
                        </div>
                    </template>
                    <template v-else>
                        <p class="citynet__kicker">{{ site.kicker }}</p>
                        <h1 class="citynet__title">Chatter.</h1>
                        <div class="grid gap-4 md:grid-cols-[1fr_.65fr]">
                            <div class="citynet__panel p-5">
                                <p class="font-bold">@mirrormike</p>
                                <p class="mt-2 text-lg">
                                    Is the construction on Alta ever going to end or are we building a new canyon?
                                </p>
                                <p class="citynet__muted mt-4 font-mono text-xs">12 replies · 38 echoes</p>
                            </div>
                            <div class="border-2 border-dashed border-[#172132] p-5">
                                <p class="citynet__kicker">Trending nearby</p>
                                <p class="mt-3 font-bold">#PierPelican<br />#ParkingAgain<br />#FreeCableBox</p>
                            </div>
                        </div>
                    </template>
                </main>
            </div>
        </template>
    </UDashboardPanel>
</template>
