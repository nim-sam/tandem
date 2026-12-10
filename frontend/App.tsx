import React from 'react';
import { useColorScheme, View } from 'react-native';
import { StatusBar } from 'expo-status-bar';
import { SafeAreaProvider } from 'react-native-safe-area-context';
import { PaperProvider } from 'react-native-paper';
import { useFonts } from 'expo-font';
import { Figtree_400Regular } from '@expo-google-fonts/figtree/400Regular';
import { Figtree_500Medium } from '@expo-google-fonts/figtree/500Medium';
import { Figtree_600SemiBold } from '@expo-google-fonts/figtree/600SemiBold';
import { Figtree_700Bold } from '@expo-google-fonts/figtree/700Bold';
import {
  NavigationContainer,
  DefaultTheme as NavLight,
  DarkTheme as NavDark,
} from '@react-navigation/native';
import { LightTheme, DarkTheme } from './src/theme';
import { AppProvider, useApp } from './src/store/AppContext';
import { TabNavigator } from './src/navigation/TabNavigator';
import { StartupScreen } from './src/screens/StartupScreen';
import { useLocalServer } from './src/hooks/useLocalServer';

// Light unless the user picked dark (or "match my phone") in Settings.
const Themed: React.FC = () => {
  const { preferences } = useApp();
  const system = useColorScheme();
  const appearance = preferences?.appearance ?? 'light';
  const dark = appearance === 'dark' || (appearance === 'system' && system === 'dark');
  const theme = dark ? DarkTheme : LightTheme;
  const base = dark ? NavDark : NavLight;
  const navTheme = {
    ...base,
    colors: {
      ...base.colors,
      background: theme.colors.background,
      card: theme.colors.background,
      text: theme.colors.onSurface,
      border: theme.colors.outlineVariant,
      primary: theme.colors.primary,
    },
  };

  return (
    <PaperProvider theme={theme}>
      <NavigationContainer theme={navTheme}>
        <StatusBar style={dark ? 'light' : 'dark'} />
        <TabNavigator />
      </NavigationContainer>
    </PaperProvider>
  );
};

export default function App() {
  const [fontsLoaded, fontError] = useFonts({ Figtree_400Regular, Figtree_500Medium, Figtree_600SemiBold, Figtree_700Bold });
  const server = useLocalServer();
  const system = useColorScheme();
  // Hold the first frame on the ground colour until the typeface is ready,
  // so headings never flash in a fallback face. If loading fails, carry on.
  if (!fontsLoaded && !fontError) {
    return <View style={{ flex: 1, backgroundColor: LightTheme.colors.background }} />;
  }
  // On the Android build the backend runs on the phone: wait for it, since
  // the app's state is loaded from it. Settings (and so the chosen
  // appearance) live there too, so this screen follows the phone's theme.
  if (server.status && server.status.stage !== 'ready') {
    return (
      <PaperProvider theme={system === 'dark' ? DarkTheme : LightTheme}>
        <StatusBar style={system === 'dark' ? 'light' : 'dark'} />
        <StartupScreen status={server.status} onRetry={server.restart} />
      </PaperProvider>
    );
  }
  return (
    <SafeAreaProvider>
      <AppProvider>
        <Themed />
      </AppProvider>
    </SafeAreaProvider>
  );
}
