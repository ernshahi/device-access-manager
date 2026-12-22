import { Badge, Button, Group, Modal, Text } from "@mantine/core";
import "@xterm/xterm/css/xterm.css";
import { useEffect, useRef, useState } from "react";
import { openTerminal } from "../api";
import { duration } from "../format";

const states = {
  connecting: { label: "Connecting", color: "blue" },
  open: { label: "Connected", color: "teal" },
  closed: { label: "Disconnected", color: "gray" },
};

/** A terminal on a device. Closing it ends the session. */
export function TerminalWindow({ device, left, onClose }: { device: string; left: number | null; onClose: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [state, setState] = useState<keyof typeof states>("connecting");
  const [round, setRound] = useState(0);

  useEffect(() => {
    let stopped = false;
    const undo: (() => void)[] = [];
    async function open() {
      // The terminal is large, so it is only loaded when someone needs it.
      const [{ Terminal }, { FitAddon }] = await Promise.all([import("@xterm/xterm"), import("@xterm/addon-fit")]);
      if (stopped || !box.current) return;
      const term = new Terminal({ fontSize: 14, scrollback: 10_000 });
      const fit = new FitAddon();
      term.loadAddon(fit);
      term.open(box.current);
      fit.fit();
      const connection = openTerminal(device, { cols: term.cols, rows: term.rows }, {
        onOutput: (data) => {
          setState("open");
          term.write(data);
        },
        onClosed: (worked) => {
          if (!worked) term.write("\r\nThe connection was lost.\r\n");
          setState("closed");
        },
      });
      term.onData((text) => connection.type(text));
      term.onResize(connection.resize);
      const watch = new ResizeObserver(() => fit.fit());
      watch.observe(box.current);
      undo.push(() => watch.disconnect(), connection.close, () => term.dispose());
      term.focus();
    }
    setState("connecting");
    open().catch(() => !stopped && setState("closed"));
    return () => {
      stopped = true;
      for (const f of undo) f();
    };
  }, [device, round]);

  // Ctrl+W deletes a word on many devices, but closes the page in many browsers.
  useEffect(() => {
    if (state !== "open") return;
    const ask = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener("beforeunload", ask);
    return () => window.removeEventListener("beforeunload", ask);
  }, [state]);

  return (
    <Modal
      opened
      fullScreen
      closeOnEscape={false} // devices use this key
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Disconnect and close" }}
      title={
        <Group gap="sm">
          <Text fw={600} fz="lg">
            {device}
          </Text>
          <Badge variant="light" tt="none" color={states[state].color}>
            {states[state].label}
          </Badge>
          {state === "closed" ? (
            <Button size="xs" variant="default" onClick={() => setRound((n) => n + 1)}>
              Connect again
            </Button>
          ) : (
            <Text size="sm" c="dimmed">
              This session is recorded.{left !== null && ` Access ends in ${duration(left)}.`}
            </Text>
          )}
        </Group>
      }
    >
      <div ref={box} className="terminal" />
    </Modal>
  );
}
