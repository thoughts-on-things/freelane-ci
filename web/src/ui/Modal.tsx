import * as Dialog from "@radix-ui/react-dialog";
import type { ReactNode } from "react";

const overlay = "fixed inset-0 z-20 bg-ground/60 backdrop-blur-[2px]";
const surface = "glass z-30 border border-ink/12 shadow-[0_40px_120px_-30px_rgb(0_0_0/0.9)]";

// Modal floats one small decision over the page, such as a confirmation.
export function Modal({
  open,
  onOpenChange,
  title,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  children: ReactNode;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className={overlay} />
        <Dialog.Content
          aria-describedby={undefined}
          className={`${surface} fixed top-[18vh] left-1/2 flex w-[min(480px,calc(100vw-32px))] -translate-x-1/2 animate-rise flex-col gap-4 rounded-2xl p-6`}
        >
          <Dialog.Title className="font-semibold text-[17px]">{title}</Dialog.Title>
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

// Sheet slides a task in from the right, keeping the page it changes in view.
export function Sheet({
  open,
  onOpenChange,
  title,
  description,
  children,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  description: string;
  children: ReactNode;
}) {
  return (
    <Dialog.Root open={open} onOpenChange={onOpenChange}>
      <Dialog.Portal>
        <Dialog.Overlay className={overlay} />
        <Dialog.Content
          className={`${surface} fixed inset-y-0 right-0 flex w-[min(560px,100vw)] animate-rise flex-col gap-6 overflow-y-auto border-y-0 border-r-0 p-7 sm:p-8`}
        >
          <div className="flex items-start gap-3">
            <div className="flex-1">
              <Dialog.Title className="font-semibold text-[22px] tracking-[-0.01em]">
                {title}
              </Dialog.Title>
              <Dialog.Description className="mt-1.5 text-[13.5px] text-dim">
                {description}
              </Dialog.Description>
            </div>
            <Dialog.Close className="h-8 rounded-[8px] border border-ink/14 px-2.5 text-[12.5px] text-dim hover:text-ink">
              Close
            </Dialog.Close>
          </div>
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
