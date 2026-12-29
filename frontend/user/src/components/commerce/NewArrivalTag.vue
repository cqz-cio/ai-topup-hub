<script setup lang="ts">
import { useId } from 'vue'

const uid = useId()
</script>

<template>
  <span class="ice-fresh" role="img" aria-label="NEW">
  <svg class="crystal" viewBox="0 0 152 56" xmlns="http://www.w3.org/2000/svg" aria-hidden="true">
  <defs>
  <clipPath :id="uid + '-window'"><rect x="1.5" y="1.5" width="149" height="53" rx="13"/></clipPath>
  <path :id="uid + '-glyph'" fill-rule="evenodd" d="M0 0H4.1L9.55 8.3V0H13.65V14.5H9.43L4.1 6.43V14.5H0ZM16.3 0H28.38V3.42H20.7V5.61H27.43V8.73H20.7V11.07H28.38V14.5H16.3ZM29.47 0H34.06L35.92 8.92L38.44 0H42.15L44.6 8.92L46.62 0H51.02L47.18 14.5H42.49L40.25 6.13L37.78 14.5H33.11Z"/>
  <linearGradient :id="uid + '-ice'" x1="0" y1=".23" x2=".96" y2=".52">
  <stop stop-color="#74a7ff"/><stop offset=".17" stop-color="#78f6ff"/><stop offset=".38" stop-color="#dcfeff"/><stop offset=".64" stop-color="#edf1ff"/><stop offset=".84" stop-color="#c8b6ff"/><stop offset="1" stop-color="#a891ff"/>
  </linearGradient>
  <linearGradient :id="uid + '-edge'" x1=".02" y1="0" x2=".94" y2=".56">
  <stop stop-color="#6893ff"/><stop offset=".09" stop-color="#fff"/><stop offset=".18" stop-color="#25eaff"/><stop offset=".26" stop-color="#ccd9ff"/><stop offset=".32" stop-color="#fff"/><stop offset=".47" stop-color="#4bb4f6"/><stop offset=".58" stop-color="#d7f7ff"/><stop offset=".74" stop-color="#fff"/><stop offset=".85" stop-color="#a466ff"/><stop offset=".92" stop-color="#fff"/><stop offset="1" stop-color="#75ffff"/>
  </linearGradient>
  <linearGradient :id="uid + '-shine'">
  <stop stop-color="#45ceff" stop-opacity="0"/><stop offset=".2" stop-color="#55e5ff" stop-opacity=".36"/><stop offset=".48" stop-color="#fff"/><stop offset=".57" stop-color="#fff" stop-opacity=".25"/><stop offset=".69" stop-color="#ffd2f3" stop-opacity=".54"/><stop offset="1" stop-color="#8baaff" stop-opacity="0"/>
  </linearGradient>
  <linearGradient :id="uid + '-ink'" x1=".2" y1="0" x2=".39" y2=".95"><stop stop-color="#32647a"/><stop offset=".6" stop-color="#21465e"/><stop offset="1" stop-color="#224962"/></linearGradient>
  <linearGradient :id="uid + '-cut'" x1="0" y1="0" x2=".18" y2="1">
  <stop stop-color="#628cfc"/><stop offset=".15" stop-color="#fff" stop-opacity=".4"/><stop offset=".35" stop-color="#d5e9ff" stop-opacity="0"/><stop offset=".68" stop-color="#cbdfff" stop-opacity=".03"/><stop offset=".9" stop-color="#75abff" stop-opacity=".3"/><stop offset="1" stop-color="#415bcf"/>
  </linearGradient>
  <radialGradient :id="uid + '-glare'"><stop stop-color="#fff"/><stop offset=".15" stop-color="#fff" stop-opacity=".93"/><stop offset="1" stop-color="#8df4ff" stop-opacity="0"/></radialGradient>
  <g :id="uid + '-light'"><circle r="15" opacity=".54" :fill="'url(#' + uid + '-glare)'"/><path fill="white" d="M0-19C1.5-2.5 2-1.7 19 0C2 1.3 1.3 2.4 0 19C-1.2 2.3-2 1.3-19 0C-2-1.6-1.4-2.3 0-19Z"/><path fill="white" opacity=".25" d="M-9-9L0-1L9-9L1 0L9 9L0 1L-9 9L-1 0Z"/></g>
  <clipPath :id="uid + '-word'"><use :href="'#' + uid + '-glyph'" transform="translate(34.65,15.2) skewX(-10) scale(1.71 1.77)"/></clipPath>
  </defs>
  <g :clip-path="'url(#' + uid + '-window)'">
  <rect width="152" height="56" fill="#f8ffff" opacity=".23"/><g opacity=".19"><rect width="152" height="56" :fill="'url(#' + uid + '-ice)'"/>
  <g fill="#fff">
  <path d="M0 0H30L17 13ZM17 13L3 32L1 17ZM17 13L39 29L19 34ZM40 3L73 2L61 12ZM84 18L65 34L42 30ZM102 1L126 1L115 8ZM130 0L144 4L139 14ZM133 29L147 17L150 31ZM99 54L121 37L115 49ZM81 44L61 55L37 55ZM16 49L19 34L34 52ZM144 56L129 47L141 38Z"/>
  </g>
  <path fill="#43d8ff" d="M0 3L17 13L1 18ZM0 34L19 34L13 54ZM33 1L60 13L17 13ZM30 53L46 43L72 56ZM108 1L139 14L119 13Z"/>
  <path fill="#946aff" d="M2 18L13 26L1 34ZM150 0L152 22L139 14ZM130 29L141 38L128 49ZM110 54L128 49L119 39ZM70 56L94 48L89 56Z"/>
  <path fill="#6d9bff" d="M0 34L12 26L19 34ZM17 13L30 1L36 8ZM0 33L14 53L0 56ZM88 0L109 0L83 9ZM61 55L78 46L93 48ZM143 53L141 38L152 32Z"/>
  <path fill="#6554ea" d="M1 12L7 2L17 13ZM13 54L19 34L24 45ZM137 15L143 4L152 20ZM152 32L145 19L133 29ZM99 54L128 49L136 55Z"/>
  <path fill="#b1fcff" d="M12 26L17 13L19 34ZM19 34L52 34L27 44ZM73 3L83 9L61 13ZM123 34L139 15L133 29ZM150 31L141 38L138 30Z"/>
  <path fill="#ffc8ee" d="M3 36L14 47L13 54ZM78 0L95 0L83 9ZM112 9L130 0L139 14ZM134 30L141 38L130 45ZM150 31L152 52L141 38Z"/>
  <path fill="#fff2b9" d="M1 7L3 17L13 13ZM137 14L143 2L146 10ZM99 54L119 39L111 49Z"/>
  <path fill="#fff" opacity=".6" d="M60 12L82 9L112 23L69 41L40 33ZM84 47L108 25L126 40ZM15 14L35 10L49 44L29 41Z"/>
  <path :fill="'url(#' + uid + '-cut)'" d="M0 0H152V56H0Z"/>
  <g stroke-width="1.1" fill="none" stroke="#fff" opacity=".86">
  <path d="M1 6L17 13L19 34L1 32M29 0L17 13L4 33L15 54L19 34L36 52L58 54L78 46L92 48L113 50L130 47L141 38L151 32L139 14L145 2M83 9L60 13L30 0M105 1L139 14L125 36L143 53M139 14L150 20"/>
  </g>
  </g><path class="crystal-facet a" d="M1 34L17 13L19 34ZM30 2L35 8L17 13ZM14 52L24 45L29 52Z" fill="#fff"/>
  <path class="crystal-facet b" d="M56 52L92 48L69 55ZM82 9L93 0L78 0ZM121 38L129 48L99 55Z" fill="#fff"/>
  <path class="crystal-facet c" d="M152 20L139 14L132 29ZM130 48L141 38L146 52ZM129 2L139 14L109 2Z" fill="#fff"/>
  <g class="crystal-sweep"><path transform="skewX(-26)" :fill="'url(#' + uid + '-shine)'" d="M-42 0H42V56H-42Z"/></g>
  <g transform="translate(34.65,15.2) skewX(-10) scale(1.71 1.77)" stroke-linejoin="round">

  <use :href="'#' + uid + '-glyph'" y=".75" fill="#fff" stroke="#fff" stroke-width=".75" opacity=".52"/>
  <use :href="'#' + uid + '-glyph'" :fill="'url(#' + uid + '-ink)'" stroke="#edffff" stroke-width=".26"/>
  </g>
  <g :clip-path="'url(#' + uid + '-word)'" opacity=".6"><g class="crystal-sweep"><path transform="skewX(-26)" :fill="'url(#' + uid + '-shine)'" d="M-25 0H25V56H-25Z"/></g></g>
  <path d="M12 3H98L19 5ZM56 51L132 51L111 54Z" fill="#fff" opacity=".35"/>
  </g>
  <rect x="1" y="1" width="150" height="54" rx="13.5" stroke="#fff" stroke-opacity=".68" stroke-width="1.9" fill="none"/>
  <rect x="3.2" y="3.2" width="145.6" height="49.6" rx="11.3" :stroke="'url(#' + uid + '-edge)'" stroke-opacity=".18" stroke-width="1.4" fill="none"/>
  <g transform="translate(17 10)"><use :href="'#' + uid + '-light'" class="crystal-glint left"/></g>
  <g transform="translate(135 46) scale(.94)"><use :href="'#' + uid + '-light'" class="crystal-glint right"/></g>
  <g transform="translate(100 4) scale(.63)"><use :href="'#' + uid + '-light'" class="crystal-glint upper"/></g>
  </svg></span>
</template>

<style scoped>
.ice-fresh{position:absolute;display:block;top:9px;left:10px;z-index:3;width:76px;height:28px;line-height:0;pointer-events:none}
.ice-fresh svg.crystal{display:block;width:100%;height:100%;overflow:visible;filter:drop-shadow(0 1px 1.6px #246a8816)}
.crystal-glint{animation:icePrism 6.8s ease-in-out infinite;animation-delay:var(--phase,0s);transform-origin:0 0;transform-box:view-box;filter:drop-shadow(0 0 1px #ffffff4a)}
.crystal-glint.right{animation-delay:calc(-5.27s + var(--phase,0s))}
.crystal-glint.upper{animation-delay:calc(-5.77s + var(--phase,0s))}
.crystal-sweep{animation:iceRun 6.8s ease-in-out infinite;animation-delay:var(--phase,0s)}
.crystal-facet{opacity:0;animation:iceCut 6.8s linear infinite;animation-delay:var(--phase,0s)}
.crystal-facet.b{animation-delay:calc(-6.15s + var(--phase,0s))}
.crystal-facet.c{animation-delay:calc(-5.4s + var(--phase,0s))}
@keyframes iceCut{0%,19%,100%{opacity:0}9%{opacity:.20}13%{opacity:.035}16%{opacity:.075}}
@keyframes iceRun{0%,4%{transform:translateX(-46px);opacity:0}13%,25%{opacity:.30}35%,100%{transform:translateX(227px);opacity:0}}
@keyframes icePrism{0%,22%,100%{transform:scale(.12) rotate(-7deg);opacity:.12}9%{transform:scale(.72) rotate(0);opacity:.9}15%{transform:scale(.43) rotate(4deg);opacity:.48}63%{transform:scale(.29) rotate(-5deg);opacity:.42}}
@media(prefers-reduced-motion:reduce){.crystal-glint,.crystal-facet{animation:none}.crystal-sweep{display:none}.crystal-glint{opacity:.4;transform:scale(.4)}}
</style>
