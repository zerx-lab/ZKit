import { PaletteIcon } from "lucide-react";
import { useId, useState } from "react";

import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { useI18n } from "@/lib/i18n";
import { useTheme } from "@/lib/theme";

const modes = ["system", "light", "dark"] as const;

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
              <label key={option} htmlFor={`${id}-${option}`} className="inline-flex min-h-8 cursor-pointer items-center gap-2 rounded-md border border-input px-2.5 text-sm hover:bg-accent has-checked:border-ring has-checked:bg-accent pointer-coarse:min-h-11">
                <input id={`${id}-${option}`} type="radio" name={id} checked={mode === option} onChange={() => setTheme(option)} className="size-4 shrink-0" />
                {t(`theme.${option}`)}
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
              className="flex-1 basis-24 font-mono"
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
