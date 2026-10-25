import { afterEach } from 'vitest';
import { resetTokenCheck } from '../api/client.ts';

afterEach(() => {
  resetTokenCheck();
});

// jsdom has no layout, so it has no scrolling. The router scrolls to the top after each navigation.
window.scrollTo = () => undefined;
// jsdom has no scrollIntoView. The Ask panel scrolls a new question into view.
Element.prototype.scrollIntoView = () => undefined;
