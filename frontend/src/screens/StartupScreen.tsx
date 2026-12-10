import React from 'react';
import { StyleSheet, View } from 'react-native';
import { Button, ProgressBar, Text } from 'react-native-paper';
import { ServerStatus } from '../../modules/tandem-server';
import { Space, useAppTheme } from '../theme';

interface Props {
  status: ServerStatus;
  onRetry: () => void;
}

// Shown while the phone's own servers start. The first launch after an
// install also unpacks the timetables and map, which takes a minute.
export const StartupScreen: React.FC<Props> = ({ status, onRetry }) => {
  const theme = useAppTheme();
  const muted = { color: theme.colors.onSurfaceVariant };

  let title = 'Starting up';
  let body = 'Loading timetables for greater Montreal.';
  if (status.stage === 'unpacking') {
    title = 'Getting Tandem ready';
    body = 'Unpacking timetables and the map of Montreal. This happens once after installing, and everything works offline afterwards.';
  } else if (status.stage === 'error') {
    title = 'Tandem could not start';
    body = status.message || 'Something went wrong while starting the route planner.';
  }

  return (
    <View style={[styles.fill, { backgroundColor: theme.colors.background }]}>
      <Text variant="headlineSmall" style={styles.title}>
        {title}
      </Text>
      <Text variant="bodyLarge" style={[styles.body, muted]}>
        {body}
      </Text>
      {status.stage === 'error' ? (
        <Button mode="contained" onPress={onRetry} style={styles.action}>
          Try again
        </Button>
      ) : (
        <View style={styles.action}>
          <ProgressBar
            progress={status.stage === 'unpacking' ? status.progress : undefined}
            indeterminate={status.stage !== 'unpacking'}
            color={theme.colors.primary}
            style={styles.bar}
          />
          {status.stage === 'unpacking' && (
            <Text variant="labelLarge" style={[styles.percent, muted]}>
              {Math.round(status.progress * 100)}%
            </Text>
          )}
        </View>
      )}
    </View>
  );
};

const styles = StyleSheet.create({
  fill: { flex: 1, justifyContent: 'center', paddingHorizontal: Space.gutter * 2 },
  title: { marginBottom: Space.gap },
  body: { marginBottom: Space.gutter * 1.5 },
  action: { alignSelf: 'stretch' },
  bar: { height: 6, borderRadius: 3 },
  percent: { marginTop: 10 },
});
