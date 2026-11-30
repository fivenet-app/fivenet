<script lang="ts" setup>
import '~/assets/css/citynet.css';
</script>

<template>
    <div class="citynet">
        <header class="citynet__top">
            <div class="citynet__shell">
                <div class="citynet__masthead">
                    <NuxtLink class="citynet__brand" to="/internet">CITYNET<small>your city, online</small></NuxtLink>
                    <div class="citynet__weather">
                        <span class="text-2xl">☀</span><span>67°F / Clear<br />Tuesday, 8:42 AM</span>
                    </div>
                </div>
                <nav class="citynet__nav" aria-label="CityNet sections">
                    <NuxtLink to="/internet">Home</NuxtLink>
                    <NuxtLink to="/internet/notices">Public notices</NuxtLink>
                    <NuxtLink to="/internet/market">The Market</NuxtLink>
                    <a href="#">Transit</a><a href="#">Services</a><a href="#">About</a>
                </nav>
            </div>
        </header>
        <main class="citynet__main citynet__shell"><slot /></main>
        <footer class="citynet__footer">
            <div class="citynet__shell citynet__footer-inner">
                <span>© CityNet Municipal Network · Est. 1998</span><span>Built for residents. Powered by optimism.</span>
            </div>
        </footer>
    </div>
</template>
