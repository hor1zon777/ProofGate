import * as DropdownMenu from '@radix-ui/react-dropdown-menu'
import { ExitIcon, GearIcon, PersonIcon } from '@radix-ui/react-icons'
import { createRoot } from 'react-dom/client'
import { defineComponent, h, onBeforeUnmount, onMounted, ref, watchEffect } from 'vue'

export default defineComponent({
  props: {
    name: { type: String, required: true },
    email: String,
  },
  emits: ['profile', 'logout'],
  setup(props, { emit }) {
    const host = ref<HTMLDivElement>()
    let root: ReturnType<typeof createRoot>
    onMounted(() => {
      root = createRoot(host.value!)
      watchEffect(() => {
        root.render(
          <DropdownMenu.Root modal={false}>
            <DropdownMenu.Trigger className="account-avatar" aria-label="账户菜单">
              {Array.from(props.name)[0]?.toUpperCase()}
            </DropdownMenu.Trigger>
            <DropdownMenu.Portal>
              <DropdownMenu.Content
                className="account-menu"
                side="bottom"
                align="end"
                sideOffset={10}
                collisionPadding={10}
              >
                <DropdownMenu.Label className="account-label">
                  <b>{props.name}</b>
                  <span>{props.email || '未设置邮箱'}</span>
                </DropdownMenu.Label>
                <DropdownMenu.Item onSelect={() => emit('profile')}>
                  <PersonIcon aria-hidden="true" />
                  个人资料
                </DropdownMenu.Item>
                <DropdownMenu.Item asChild>
                  <a href="#security">
                    <GearIcon aria-hidden="true" />
                    设置
                  </a>
                </DropdownMenu.Item>
                <DropdownMenu.Separator />
                <DropdownMenu.Item className="account-logout" onSelect={() => emit('logout')}>
                  <ExitIcon aria-hidden="true" />
                  退出登录
                </DropdownMenu.Item>
              </DropdownMenu.Content>
            </DropdownMenu.Portal>
          </DropdownMenu.Root>,
        )
      })
    })
    onBeforeUnmount(() => root.unmount())
    return () => h('div', { ref: host, class: 'account-trigger' })
  },
})
