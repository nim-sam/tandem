import React, { useEffect, useRef, useState } from 'react';
import { Animated, Easing, LayoutChangeEvent, StyleProp, StyleSheet, ViewStyle } from 'react-native';
import { motionReduced } from '../utils/motion';

// Unwraps content with a glide: the height grows from the closed view's to the
// open view's while the open content slides down into place and fades in, the
// closed view fading out. Closing plays it backwards. Without a `closed` view
// it unwraps from nothing (a list of stops, a details panel).
//
// Built on Animated so it runs the same in a browser and on the phone. Both
// views are measured as they are laid out; while moving, the box clips to the
// animated height. At rest the open view lays out normally, so content that
// grows inside it (a nested Unfold) is not held to a fixed height.

const EASE = Easing.bezier(0.2, 0, 0, 1); // fast start, long soft landing
const OPEN_MS = 340;
const CLOSE_MS = 260;
const SLIDE = 14; // how far the content glides down as it unwraps, in px

type Phase = 'open' | 'closed' | 'moving';

export const Unfold: React.FC<{
  open: boolean;
  closed?: React.ReactNode;
  children: React.ReactNode;
  style?: StyleProp<ViewStyle>;
}> = ({ open, closed, children, style }) => {
  const progress = useRef(new Animated.Value(open ? 1 : 0)).current;
  const [phase, setPhase] = useState<Phase>(open ? 'open' : 'closed');
  // Measured heights; -1 until laid out. A missing closed view is 0 high.
  const [closedH, setClosedH] = useState(closed ? -1 : 0);
  const [openH, setOpenH] = useState(-1);
  const target: Phase = open ? 'open' : 'closed';

  useEffect(() => {
    if (phase !== target) setPhase('moving');
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);

  useEffect(() => {
    if (phase !== 'moving') return;
    if (openH < 0 || closedH < 0) return; // the view moved to is laid out next frame
    const settle = () => {
      setPhase(target);
      // Measured again when next shown: the content may change meanwhile.
      if (open && closed) setClosedH(-1);
      if (!open) setOpenH(-1);
    };
    if (motionReduced()) {
      progress.setValue(open ? 1 : 0);
      settle();
      return;
    }
    const run = Animated.timing(progress, {
      toValue: open ? 1 : 0,
      duration: open ? OPEN_MS : CLOSE_MS,
      easing: EASE,
      useNativeDriver: false, // height cannot run on the native driver
    });
    run.start(({ finished }) => finished && settle());
    return () => run.stop();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [phase, open, openH, closedH]);

  const moving = phase === 'moving';
  // While one side is not measured yet, hold the other side's height.
  const from = closedH >= 0 ? closedH : openH;
  const to = openH >= 0 ? openH : closedH;
  const height = progress.interpolate({
    inputRange: [0, 1],
    outputRange: [Math.max(from, 0), Math.max(to, 0)],
  });

  const measure = (set: (h: number) => void) => (e: LayoutChangeEvent) => set(e.nativeEvent.layout.height);

  // The same two slots in every phase, so the open content keeps its state
  // (a list opened inside it) as it goes from moving to at rest.
  return (
    <Animated.View style={[style, moving && { height, overflow: 'hidden' }]}>
      {closed !== undefined && phase !== 'open' && (
        <Animated.View
          onLayout={measure(setClosedH)}
          pointerEvents={moving ? 'none' : 'auto'}
          style={
            moving && [
              styles.layer,
              {
                opacity: progress.interpolate({
                  inputRange: [0, 0.45],
                  outputRange: [1, 0],
                  extrapolate: 'clamp',
                }),
              },
            ]
          }
        >
          {closed}
        </Animated.View>
      )}
      {phase !== 'closed' && (
        <Animated.View
          onLayout={measure(setOpenH)}
          pointerEvents={moving && !open ? 'none' : 'auto'}
          style={
            moving && [
              styles.layer,
              {
                opacity: progress.interpolate({
                  inputRange: [0.1, 0.8],
                  outputRange: [0, 1],
                  extrapolate: 'clamp',
                }),
                transform: [
                  {
                    translateY: progress.interpolate({
                      inputRange: [0, 1],
                      outputRange: [-SLIDE, 0],
                    }),
                  },
                ],
              },
            ]
          }
        >
          {children}
        </Animated.View>
      )}
    </Animated.View>
  );
};

const styles = StyleSheet.create({
  layer: { position: 'absolute', top: 0, left: 0, right: 0 },
});
