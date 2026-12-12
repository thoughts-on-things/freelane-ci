import { ConnectError } from "@connectrpc/connect";
import * as Dialog from "@radix-ui/react-dialog";
import { type ReactNode, useState } from "react";
import { buttonClass } from "./atoms";

export const overlay = "fixed inset-0 z-20 bg-ground/70 backdrop-blur-[2px]";
export const surface = "fixed z-30 border border-ink/15 bg-raised shadow-2xl animate-rise";

export function Confirm({
  title,
  action,
  children,
  onConfirm,
  onClose,
}: {
  title: string;
  action: string;
  children: ReactNode;
  onConfirm: () => Promise<unknown>;
  onClose: () => void;
}) {
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  async function confirm() {
    setBusy(true);
    setError("");
    try {
      await onConfirm();
      onClose();
    } catch (e) {
      setError(ConnectError.from(e).rawMessage);
      setBusy(false);
    }
  }
  return (
    <Dialog.Root
      open
      onOpenChange={(open) => {
        if (!open && !busy) onClose();
      }}
    >
      <Dialog.Portal>
        <Dialog.Overlay className={overlay} />
        <Dialog.Content
          className={`${surface} top-[18dvh] left-1/2 flex max-h-[78dvh] w-[min(440px,calc(100vw-28px))] -translate-x-1/2 flex-col gap-3 overflow-auto rounded-lg p-5`}
        >
          <Dialog.Title className="font-semibold text-[18px]">{title}</Dialog.Title>
          <Dialog.Description className="text-[13.5px] text-dim">{children}</Dialog.Description>
          {error && (
            <p role="alert" className="text-attn">
              {error}
            </p>
          )}
          <div className="mt-3 flex flex-wrap justify-end gap-2">
            <Dialog.Close className={buttonClass()} disabled={busy}>
              Cancel
            </Dialog.Close>
            <button
              type="button"
              disabled={busy}
              className={buttonClass("warning")}
              onClick={confirm}
            >
              {action}
            </button>
          </div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

export function Sheet({
  onClose,
  title,
  description,
  children,
}: {
  onClose: () => void;
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <Dialog.Root open onOpenChange={(open) => !open && onClose()}>
      <Dialog.Portal>
        <Dialog.Overlay className={overlay} />
        <Dialog.Content
          className={`${surface} inset-y-0 right-0 flex w-[min(520px,100vw)] flex-col overflow-y-auto border-y-0 border-r-0`}
        >
          <div className="flex items-start gap-3 border-line border-b p-5 sm:p-6">
            <div className="flex-1">
              <Dialog.Title className="font-semibold text-[20px] tracking-tight">
                {title}
              </Dialog.Title>
              <Dialog.Description className="mt-1 text-[13px] text-dim">
                {description}
              </Dialog.Description>
            </div>
            <Dialog.Close className={buttonClass("quiet")}>Close</Dialog.Close>
          </div>
          <div className="flex flex-col gap-6 p-5 sm:p-6">{children}</div>
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
