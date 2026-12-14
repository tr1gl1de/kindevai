import type { InputHTMLAttributes, Ref, SelectHTMLAttributes, TextareaHTMLAttributes } from "react";

/** The bare controls. A form uses ui/Field, which adds the visible label, the hint and the error; alone they need a name. */
interface State<E> {
  invalid?: boolean;
  ref?: Ref<E>;
}

export const Input = ({ invalid, ...rest }: State<HTMLInputElement> & InputHTMLAttributes<HTMLInputElement>) => (
  <input aria-invalid={invalid || undefined} {...rest} />
);

export const TextArea = ({ invalid, ...rest }: State<HTMLTextAreaElement> & TextareaHTMLAttributes<HTMLTextAreaElement>) => (
  <textarea aria-invalid={invalid || undefined} {...rest} />
);

export const Select = ({ invalid, ...rest }: State<HTMLSelectElement> & SelectHTMLAttributes<HTMLSelectElement>) => (
  <select aria-invalid={invalid || undefined} {...rest} />
);
