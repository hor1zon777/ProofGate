import { OTPInput, REGEXP_ONLY_DIGITS, type SlotProps } from 'input-otp'
import { createRoot } from 'react-dom/client'
import { defineComponent, h, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import './input-otp.css'

function InputOTPGroup({ slots }: { slots: SlotProps[] }) {
  return (
    <div className="otp-group" aria-hidden="true">
      {slots.map(({ char, isActive, hasFakeCaret }, index) => (
        <span key={index} className="otp-slot" data-active={isActive}>
          {char}
          {hasFakeCaret && <span className="otp-caret" />}
        </span>
      ))}
    </div>
  )
}

export default defineComponent({
  props: {
    invalid: Boolean,
    modelValue: { type: String, required: true },
    id: { type: String, required: true },
  },
  emits: ['update:modelValue', 'complete'],
  setup(props, { emit }) {
    const host = ref<HTMLDivElement>()
    let root: ReturnType<typeof createRoot>
    function render(value: string) {
      root.render(
        <OTPInput
          id={props.id}
          type="text"
          inputMode="numeric"
          autoComplete="one-time-code"
          aria-invalid={props.invalid}
          required
          minLength={6}
          maxLength={6}
          pattern={REGEXP_ONLY_DIGITS}
          pasteTransformer={(text) => text.replace(/[\s-]/g, '')}
          value={value}
          onComplete={() => emit('complete')}
          onChange={(next) => {
            // Keep the controlled input in sync during React's change event.
            render(next)
            emit('update:modelValue', next)
          }}
          containerClassName={props.invalid ? 'otp-row otp-invalid' : 'otp-row'}
          render={({ slots }) => (
            <>
              <InputOTPGroup slots={slots.slice(0, 3)} />
              <span aria-hidden="true" className="otp-separator" />
              <InputOTPGroup slots={slots.slice(3)} />
            </>
          )}
        />,
      )
    }
    onMounted(() => {
      root = createRoot(host.value!)
      render(props.modelValue)
    })
    watch(
      () => [props.modelValue, props.invalid],
      () => render(props.modelValue),
    )
    onBeforeUnmount(() => root.unmount())
    return () => h('div', { ref: host })
  },
})
