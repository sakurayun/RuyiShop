'use client';

import * as React from 'react';
import {
  TabGroup as TabGroupPrimitive,
  TabList as TabListPrimitive,
  Tab as TabPrimitive,
  TabPanel as TabPanelPrimitive,
  TabPanels as TabPanelsPrimitive,
} from '@headlessui/react';
import {
  AnimatePresence,
  motion,
  type HTMLMotionProps,
  type Transition,
} from 'motion/react';

import {
  Highlight,
  HighlightItem,
  type HighlightProps,
  type HighlightItemProps,
} from '~/components/animate-ui/primitives/effects/highlight';
import {
  AutoHeight,
  type AutoHeightProps,
} from '~/components/animate-ui/primitives/effects/auto-height';
import { getStrictContext } from '~/lib/get-strict-context';
import { useControlledState } from '~/hooks/use-controlled-state';

type TabsContextType = {
  selectedIndex: number;
  setSelectedIndex: (index: number) => void;
};

const [TabsProvider, useTabs] =
  getStrictContext<TabsContextType>('HeadlessTabsContext');

type TabGroupProps<TTag extends React.ElementType = 'div'> =
  React.ComponentProps<typeof TabGroupPrimitive<TTag>> & {
    as?: TTag;
  };

function TabGroup<TTag extends React.ElementType = 'div'>({
  selectedIndex,
  defaultIndex = 0,
  onChange,
  ...props
}: TabGroupProps<TTag>) {
  const [index, setIndex] = useControlledState({
    value: selectedIndex,
    defaultValue: defaultIndex,
    onChange,
  });

  return (
    <TabsProvider
      value={{
        selectedIndex: index ?? 0,
        setSelectedIndex: (i) => setIndex(i),
      }}
    >
      <TabGroupPrimitive
        data-slot="tab-group"
        selectedIndex={index}
        defaultIndex={defaultIndex}
        onChange={setIndex}
        {...props}
      />
    </TabsProvider>
  );
}

type TabHighlightProps = Omit<HighlightProps, 'controlledItems' | 'value'>;

function TabHighlight({
  transition = { type: 'spring', stiffness: 200, damping: 25 },
  ...props
}: TabHighlightProps) {
  const { selectedIndex } = useTabs();
  return (
    <Highlight
      data-slot="tab-highlight"
      controlledItems
      value={String(selectedIndex)}
      transition={transition}
      click={false}
      {...props}
    />
  );
}

type TabHighlightItemProps = HighlightItemProps & {
  index: number;
};

function TabHighlightItem({ index, ...props }: TabHighlightItemProps) {
  return (
    <HighlightItem
      data-slot="tab-highlight-item"
      value={String(index)}
      {...props}
    />
  );
}

type TabListProps<TTag extends React.ElementType = 'div'> = React.ComponentProps<
  typeof TabListPrimitive<TTag>
>;

function TabList<TTag extends React.ElementType = 'div'>(
  props: TabListProps<TTag>,
) {
  return <TabListPrimitive data-slot="tab-list" {...props} />;
}

type TabProps<TTag extends React.ElementType = 'button'> = React.ComponentProps<
  typeof TabPrimitive<TTag>
> & {
  index?: number;
};

function Tab<TTag extends React.ElementType = 'button'>({
  index: _index,
  ...props
}: TabProps<TTag>) {
  return <TabPrimitive data-slot="tab" {...props} />;
}

type TabPanelProps<TTag extends React.ElementType = typeof motion.div> =
  React.ComponentProps<typeof TabPanelPrimitive<'div'>> &
    HTMLMotionProps<'div'> & {
      as?: TTag;
      transition?: Transition;
    };

function TabPanel({
  transition = { duration: 0.5, ease: 'easeInOut' },
  ...props
}: TabPanelProps) {
  return (
    <AnimatePresence mode="wait">
      <TabPanelPrimitive
        as={motion.div}
        data-slot="tab-panel"
        initial={{ opacity: 0, filter: 'blur(4px)' }}
        animate={{ opacity: 1, filter: 'blur(0px)' }}
        exit={{ opacity: 0, filter: 'blur(4px)' }}
        transition={transition}
        {...props}
      />
    </AnimatePresence>
  );
}

type TabPanelsProps = React.ComponentProps<typeof TabPanelsPrimitive> &
  Omit<AutoHeightProps, 'children'> & {
    mode?: 'auto-height' | 'layout';
    transition?: Transition;
  };

function TabPanels({
  mode = 'auto-height',
  transition = { type: 'spring', stiffness: 200, damping: 25 },
  children,
  ...props
}: TabPanelsProps) {
  const { selectedIndex } = useTabs();

  if (mode === 'auto-height') {
    return (
      <TabPanelsPrimitive data-slot="tab-panels" {...props}>
        <AutoHeight deps={[selectedIndex]} transition={transition}>
          {children}
        </AutoHeight>
      </TabPanelsPrimitive>
    );
  }

  return (
    <TabPanelsPrimitive data-slot="tab-panels" {...props}>
      {children}
    </TabPanelsPrimitive>
  );
}

export {
  TabGroup,
  TabHighlight,
  TabHighlightItem,
  TabList,
  Tab,
  TabPanel,
  TabPanels,
  useTabs,
  type TabGroupProps,
  type TabHighlightProps,
  type TabHighlightItemProps,
  type TabListProps,
  type TabProps,
  type TabPanelProps,
  type TabPanelsProps,
};
