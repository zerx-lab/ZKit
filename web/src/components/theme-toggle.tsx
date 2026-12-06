import { PaletteIcon } from "lucide-react";
import { useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";
import { useTheme } from "@/lib/theme";

const modes = ["system", "light", "dark"] as const;

// Ant Design preset palette; red is reserved for errors and destructive actions.
const presets = [
  ["#1677ff", "theme.presetDaybreak"],
  ["#2f54eb", "theme.presetGeek"],
  ["#722ed1", "theme.presetPurple"],
  ["#13c2c2", "theme.presetCyan"],
  ["#52c41a", "theme.presetGreen"],
  ["#fa8c16", "theme.presetOrange"],
  ["#eb2f96", "theme.presetMagenta"],
] as const;

export function ThemeToggle() {
  const { mode, setTheme, accent, defaultAccent, setAccent, resetAccent } = useTheme();
  const { t } = useI18n();
  const id = useId();
  const [draft, setDraft] = useState<string | null>(null);
  const [invalid, setInvalid] = useState(false);

  function clearDraft() {
    setDraft(null);
    setInvalid(false);
  }

  return (
    <Dialog onOpenChange={clearDraft}>
      <DialogTrigger asChild>
        <Button variant="ghost" size="icon-sm" type="button" aria-label={t("theme.title")} title={t("theme.title")}>
          <PaletteIcon className="size-4" />
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-sm" showCloseButton={false}>
        <DialogHeader>
          <DialogTitle>{t("theme.title")}</DialogTitle>
          <DialogDescription>{t("theme.description")}</DialogDescription>
        </DialogHeader>
        <fieldset className="min-w-0">
          <legend className="mb-2 text-sm font-medium">{t("theme.mode")}</legend>
          <div className="flex flex-wrap gap-2">
            {modes.map((option) => (
              <label key={option} htmlFor={`${id}-${option}`} className="inline-flex min-h-8 cursor-pointer items-center gap-2 rounded-sm border border-input px-2.5 text-sm hover:bg-accent has-checked:border-ring has-checked:bg-accent pointer-coarse:min-h-11">
                <input id={`${id}-${option}`} type="radio" name={id} checked={mode === option} onChange={() => setTheme(option)} className="size-4 shrink-0" />
                {t(`theme.${option}`)}
              </label>
            ))}
          </div>
        </fieldset>
        <fieldset className="min-w-0">
          <legend className="mb-2 text-sm font-medium">{t("theme.presets")}</legend>
          <div className="flex flex-wrap gap-2">
            {presets.map(([color, label]) => (
              <label
                key={color}
                title={t(label)}
                className="relative grid size-7 cursor-pointer place-items-center rounded-full border border-transparent has-checked:border-foreground has-focus-visible:outline-1 has-focus-visible:outline-offset-1 has-focus-visible:outline-ring pointer-coarse:size-10"
              >
                <input
                  type="radio"
                  name={`${id}-preset`}
                  value={color}
                  checked={accent === color}
                  onChange={() => {
                    setAccent(color);
                    clearDraft();
                  }}
                  aria-label={t(label)}
                  className="sr-only"
                />
                <span aria-hidden="true" className="size-5 rounded-full forced-color-adjust-none" style={{ backgroundColor: color }} />
              </label>
            ))}
          </div>
        </fieldset>
        <form
          className="grid gap-2"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            if (setAccent(draft ?? accent)) clearDraft();
            else setInvalid(true);
          }}
        >
          <label htmlFor={`${id}-accent`} className="text-sm font-medium">{t("theme.accent")}</label>
          <div className="flex flex-wrap items-center gap-2">
            <Input
              id={`${id}-accent`}
              type="color"
              value={accent}
              className="w-10 shrink-0 cursor-pointer p-1"
              onChange={(event) => {
                setAccent(event.currentTarget.value);
                clearDraft();
              }}
            />
            <Input
              aria-label={t("theme.hex")}
              aria-invalid={invalid || undefined}
              aria-describedby={invalid ? `${id}-error` : undefined}
              autoCapitalize="off"
              spellCheck={false}
              wrapperClassName="flex-1 basis-24"
              className="font-mono"
              value={draft ?? accent}
              onChange={(event) => {
                setDraft(event.currentTarget.value);
                setInvalid(false);
              }}
            />
            <Button variant="outline" type="submit">{t("theme.apply")}</Button>
          </div>
          {invalid && <p id={`${id}-error`} role="alert" className="text-sm text-destructive">{t("theme.invalidHex")}</p>}
        </form>
        <div className="flex flex-wrap items-center justify-between gap-2 border-t pt-3">
          <Button
            variant="outline"
            size="sm"
            type="button"
            disabled={accent === defaultAccent && draft === null}
            onClick={() => {
              resetAccent();
              clearDraft();
            }}
          >
            {t("theme.resetAccent")}
          </Button>
          <DialogClose asChild>
            <Button variant="outline" size="sm" type="button">{t("theme.done")}</Button>
          </DialogClose>
        </div>
      </DialogContent>
    </Dialog>
  );
}
