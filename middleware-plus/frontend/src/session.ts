import type { InjectionKey, Ref } from 'vue'

export const CURRENT_USER: InjectionKey<Ref<string>> = Symbol('currentUser')
