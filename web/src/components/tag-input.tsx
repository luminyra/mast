import { X } from "lucide-react";
import { useId, useState } from "react";
import { useTranslation } from "react-i18next";
import { cn } from "cn";

// A name may hold spaces, such as a city's; a comma or a line ends it.
const splitList = (text: string) => text.split(/[,\n]+/).map((x) => x.trim()).filter(Boolean);

// TagInput edits a list of names as chips: Enter or a comma adds what is
// typed, Backspace on an empty field takes the last chip back, and
// suggestions under the field add a known name with one click.
export function TagInput({ id, value, onChange, placeholder, suggestions = [], mono, disabled, "aria-label": label, "aria-invalid": invalid }: { id?: string; value: string[]; onChange: (value: string[]) => void; placeholder?: string; suggestions?: string[]; mono?: boolean; disabled?: boolean; "aria-label"?: string; "aria-invalid"?: boolean }) {
  const { t } = useTranslation();
  const [draft, setDraft] = useState("");
  const [focused, setFocused] = useState(false);
  const listId = useId();
  const tags = value;
  const set = (next: string[]) => onChange([...new Set(next)]);
  const add = (text: string) => {
    const more = splitList(text);
    if (more.length) set([...tags, ...more]);
    setDraft("");
  };
  const offered = disabled ? [] : suggestions.filter((s) => !tags.includes(s) && (!draft || s.toLowerCase().includes(draft.toLowerCase()))).slice(0, 8);
  return (
    <div className="flex flex-col gap-2">
      <div
        className={cn(
          "flex min-h-10 flex-wrap items-center gap-1.5 rounded-lg border border-input bg-transparent px-2 py-1.5 shadow-soft transition-[color,box-shadow] dark:bg-card",
          focused && "border-ring ring-3 ring-ring/25",
          invalid && "border-destructive ring-3 ring-destructive/20",
          disabled && "opacity-70",
        )}
        onClick={(e) => (e.currentTarget.querySelector("input") as HTMLInputElement | null)?.focus()}
      >
        {tags.map((tag) => (
          <span key={tag} className={cn("inline-flex h-7 items-center gap-1 rounded-md bg-muted pl-2.5 text-sm", disabled ? "pr-2.5" : "pr-1", mono && "font-mono text-[13px]")}>
            {tag}
            {!disabled && (
              <button type="button" aria-label={t("common.removeItem", { name: tag })} className="grid size-5 place-items-center rounded text-muted-foreground hover:bg-background hover:text-foreground" onClick={() => set(tags.filter((x) => x !== tag))}>
                <X className="size-3.5" />
              </button>
            )}
          </span>
        ))}
        <input
          id={id}
          value={draft}
          disabled={disabled}
          aria-label={label}
          aria-invalid={invalid}
          aria-describedby={offered.length ? listId : undefined}
          placeholder={tags.length ? "" : placeholder}
          spellCheck={false}
          autoComplete="off"
          className={cn("h-7 min-w-28 flex-1 bg-transparent px-1 text-sm outline-none placeholder:text-muted-foreground", mono && "font-mono text-[13px]")}
          onFocus={() => setFocused(true)}
          onBlur={() => {
            setFocused(false);
            if (draft.trim()) add(draft);
          }}
          onChange={(e) => {
            const v = e.target.value;
            if (v.endsWith(",")) add(v);
            else setDraft(v);
          }}
          onPaste={(e) => {
            const text = e.clipboardData.getData("text");
            if (/[,\n]/.test(text.trim())) {
              e.preventDefault();
              add(draft + text);
            }
          }}
          onKeyDown={(e) => {
            if (e.key === "Enter") {
              e.preventDefault();
              if (draft.trim()) add(draft);
            } else if (e.key === "Backspace" && draft === "" && tags.length) {
              e.preventDefault();
              setDraft(tags[tags.length - 1]);
              set(tags.slice(0, -1));
            }
          }}
        />
      </div>
      {offered.length > 0 && (
        <div id={listId} className="flex flex-wrap gap-1.5">
          {offered.map((s) => (
            <button key={s} type="button" className={cn("h-7 rounded-md border border-dashed px-2 text-xs text-muted-foreground outline-ring hover:border-solid hover:bg-muted hover:text-foreground focus-visible:outline-2", mono && "font-mono")} onMouseDown={(e) => e.preventDefault()} onClick={() => add(s)}>
              + {s}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
