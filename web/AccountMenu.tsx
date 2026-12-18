import * as DropdownMenu from '@radix-ui/react-dropdown-menu'
import { ExitIcon, GearIcon, LockClosedIcon, PersonIcon } from '@radix-ui/react-icons'
import { createRef } from 'react'
import { createRoot } from 'react-dom/client'
import { defineComponent, h, onBeforeUnmount, onMounted, ref, watchEffect } from 'vue'

export default defineComponent({
  props: {
    name: { type: String, required: true },
    email: String,
  },
  emits: ['profile', 'password', 'logout'],
  setup(props, { emit }) {
    const host = ref<HTMLDivElement>()
    const content = createRef<HTMLDivElement>()
    let root: ReturnType<typeof createRoot>
    let menuOpen = false
    let pendingDialog: 'profile' | 'password' | undefined
    function openDialog(action: 'profile' | 'password') {
      // Wait until Radix releases Escape and returns focus to the trigger.
      pendingDialog = action
    }
    onMounted(() => {
      root = createRoot(host.value!)
      watchEffect(() => {
        const initials = props.name
          .trim()
          .split(/\s+/)
          .slice(0, 2)
          .map((word) => Array.from(word)[0]?.toUpperCase())
          .join('')
        root.render(
          <DropdownMenu.Root
            modal={false}
            onOpenChange={(open) => {
              menuOpen = open
              // Reopening during the exit animation skips Radix's mount autofocus.
              if (open) {
                pendingDialog = undefined
                content.current?.focus({ preventScroll: true })
              }
            }}
          >
            <DropdownMenu.Trigger className="account-avatar" aria-label="账户菜单">
              {initials}
            </DropdownMenu.Trigger>
            <DropdownMenu.Portal>
              <DropdownMenu.Content
                ref={content}
                className="account-menu"
                side="bottom"
                align="end"
                sideOffset={6}
                collisionPadding={10}
                onInteractOutside={(event) => {
                  // The trigger already toggles the menu, even while it is animating out.
                  if (event.target instanceof Node && host.value?.contains(event.target)) {
                    event.preventDefault()
                  }
                }}
                onCloseAutoFocus={(event) => {
                  // A delayed Escape cleanup must not steal focus from a reopened menu.
                  if (menuOpen) event.preventDefault()
                  else if (pendingDialog) {
                    emit(pendingDialog)
                    pendingDialog = undefined
                  }
                }}
              >
                <DropdownMenu.Label className="account-label">
                  <span className="account-avatar" aria-hidden="true">
                    {initials}
                  </span>
                  <span className="account-name">
                    <b title={props.name}>{props.name}</b>
                    <span title={props.email}>{props.email || '未设置邮箱'}</span>
                  </span>
                </DropdownMenu.Label>
                <DropdownMenu.Item onSelect={() => openDialog('profile')}>
                  <PersonIcon aria-hidden="true" />
                  个人资料
                </DropdownMenu.Item>
                <DropdownMenu.Item onSelect={() => openDialog('password')}>
                  <LockClosedIcon aria-hidden="true" />
                  修改密码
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
