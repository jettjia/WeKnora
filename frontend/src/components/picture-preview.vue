<script setup lang="ts">
import { watch } from "vue"

const props = defineProps(['reviewImg', 'reviewUrl'])
const emit = defineEmits(['closePreImg'])
const close = () => {
    emit('closePreImg')
}
</script>
<template>
    <!-- reviewUrl 为空时绝不打开查看器：空 images 会渲染"图片无法显示"的坏图态 -->
    <t-image-viewer v-if="reviewImg && reviewUrl" :visible="true" closeOnOverlay closeOnEscKeydown
        @close="close" :images="[reviewUrl]">
    </t-image-viewer>
</template>
<style scoped lang="less"></style>
