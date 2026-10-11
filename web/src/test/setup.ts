// jsdom has no layout, so it has no scrolling. The router scrolls to the top after each navigation.
window.scrollTo = () => undefined;
