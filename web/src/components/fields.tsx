import { DateTimePicker } from "@luminyra/console/date-picker";
import { FormField } from "@luminyra/console/form-field";
import { SelectDropdown, type Option } from "@luminyra/console/select-dropdown";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@luminyra/console/ui/field";
import { Input } from "@luminyra/console/ui/input";
import { Switch } from "@luminyra/console/ui/switch";
import { ToggleGroup, ToggleGroupItem } from "@luminyra/console/ui/toggle-group";
import { cn } from "cn";
import type { ReactNode } from "react";
import type { Control, FieldPath, FieldValues } from "react-hook-form";

// The fields of the forms, each a FormField over one value of
// a react-hook-form form.

interface Common<T extends FieldValues> {
  control: Control<T>;
  name: FieldPath<T>;
  label?: ReactNode;
  description?: ReactNode;
  className?: string;
}

// TextField is a line of text; mono for what is written as in the document:
// names, paths, durations and addresses.
export function TextField<T extends FieldValues>({ control, name, label, description, className, placeholder, mono, disabled, type, list, ariaLabel }: Common<T> & { ariaLabel?: string; placeholder?: string; mono?: boolean; disabled?: boolean; type?: string; list?: string }) {
  return (
    <FormField control={control} name={name} label={label} description={description} className={className}>
      {(field) => <Input {...field} value={field.value ?? ""} type={type} list={list} aria-label={ariaLabel} disabled={disabled || field.disabled} placeholder={placeholder} spellCheck={false} autoComplete="off" className={cn(mono && "font-mono")} />}
    </FormField>
  );
}

// MomentField is a day and a time of it, in the browser's zone.
export function MomentField<T extends FieldValues>({ control, name, label, description, className }: Common<T>) {
  return (
    <FormField control={control} name={name} label={label} description={description} className={className}>
      {(field) => <DateTimePicker {...field} value={field.value ?? ""} clearable />}
    </FormField>
  );
}

export function SwitchField<T extends FieldValues>({ control, name, label, description, className }: Common<T>) {
  return (
    <FormField control={control} name={name} className={className}>
      {({ value, onChange, id, disabled }) => (
        <Field orientation="horizontal">
          <Switch id={id} checked={!!value} onCheckedChange={onChange} disabled={disabled} />
          <FieldContent>
            <FieldLabel htmlFor={id}>{label}</FieldLabel>
            {description && <FieldDescription>{description}</FieldDescription>}
          </FieldContent>
        </Field>
      )}
    </FormField>
  );
}

export function SelectField<T extends FieldValues>({ control, name, label, description, className, items, placeholder, ariaLabel }: Common<T> & { ariaLabel?: string; items: Option[]; placeholder?: string }) {
  return (
    <FormField control={control} name={name} label={label} description={description} className={className}>
      {(field) => <SelectDropdown id={field.id} aria-label={ariaLabel} items={items} value={field.value ?? ""} onChange={field.onChange} placeholder={placeholder} disabled={field.disabled} aria-invalid={field["aria-invalid"]} />}
    </FormField>
  );
}

// ChoiceField picks one of a few options laid side by side.
export function ChoiceField<T extends FieldValues>({ control, name, label, description, className, items }: Common<T> & { items: Option[] }) {
  return (
    <FormField control={control} name={name} label={label} description={description} className={className}>
      {(field) => (
        <ToggleGroup variant="outline" spacing={0} aria-label={typeof label === "string" ? label : undefined} value={[field.value]} disabled={field.disabled} onValueChange={(v) => v[0] && field.onChange(v[0])} className="w-fit! flex-wrap">
          {items.map((o) => (
            <ToggleGroupItem key={o.value} value={o.value} className="h-10 px-3.5 data-pressed:bg-brand-wash data-pressed:text-brand-ink">
              {o.label}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      )}
    </FormField>
  );
}
