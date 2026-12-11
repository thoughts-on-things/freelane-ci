import * as Dialog from "@radix-ui/react-dialog";
import type { ReactNode } from "react";

// Modal floats one small task over the page, in glass like the palette.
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
        <Dialog.Overlay className="fixed inset-0 bg-ground/55 backdrop-blur-[2px]" />
        <Dialog.Content
          aria-describedby={undefined}
          className="glass fixed top-[18vh] left-1/2 flex w-[min(520px,calc(100vw-32px))] -translate-x-1/2 animate-rise flex-col gap-4 rounded-lg border border-ink/15 p-5 shadow-[0_24px_80px_-24px_rgb(0_0_0/0.9)]"
        >
          <Dialog.Title className="font-semibold text-[15px]">{title}</Dialog.Title>
          {children}
        </Dialog.Content>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
