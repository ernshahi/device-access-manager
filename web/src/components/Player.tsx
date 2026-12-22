import { Loader, Modal, Text } from "@mantine/core";
import "asciinema-player/dist/bundle/asciinema-player.css";
import { useContext, useEffect, useRef, useState } from "react";
import { getRecording, Refused, SignedOut, type PastSession } from "../api";
import { when } from "../format";
import { SignedOutContext } from "../hooks";

/** Plays a finished session as the engineer saw it. */
export function Player({ session, onClose }: { session: PastSession; onClose: () => void }) {
  const box = useRef<HTMLDivElement>(null);
  const [problem, setProblem] = useState<string | null>(null);
  const [ready, setReady] = useState(false);
  const onSignedOut = useContext(SignedOutContext);

  useEffect(() => {
    let stopped = false;
    let player: { dispose: () => void } | undefined;
    async function open() {
      try {
        // The player is large, so it is only loaded when someone needs it.
        const [data, { create }] = await Promise.all([getRecording(session.recording), import("asciinema-player")]);
        if (stopped || !box.current) return;
        player = create({ data }, box.current, { autoPlay: true, idleTimeLimit: 2, fit: "width", controls: true });
        setReady(true);
      } catch (e) {
        if (stopped) return;
        if (e instanceof SignedOut) return onSignedOut();
        setProblem(e instanceof Refused ? e.message : "The recording could not be loaded. Close this and try again.");
      }
    }
    open();
    return () => {
      stopped = true;
      player?.dispose();
    };
  }, [session.recording, onSignedOut]);

  return (
    <Modal
      opened
      centered
      size="xl"
      onClose={onClose}
      closeButtonProps={{ "aria-label": "Close" }}
      title={
        <Text fw={600} fz="lg">
          {session.user} on {session.device}
        </Text>
      }
    >
      <Text c="dimmed" size="sm" mb="md">
        Started {when(session.started)}. Pauses longer than 2 seconds are shortened.
      </Text>
      {problem ? <Text role="alert">{problem}</Text> : !ready && <Loader aria-label="Loading" />}
      <div ref={box} />
    </Modal>
  );
}
