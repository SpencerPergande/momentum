import { test, expect } from '../support/fixtures';
import { BOTH_LINE, PITCH } from '../support/spec';
import { devForm, googleButton } from '../support/ui';

// Workflow 1, first step: "A logged-out visitor opens the app and sees the
// landing page: the Momentum name, a grid of squares that fills in over five
// weeks, the pitch line, and 'Continue with Google.'"

test.describe('Workflow 1: landing page', () => {
  test.beforeEach(async ({ page }) => {
    await page.goto('/');
  });

  test('shows the Momentum name', async ({ page }) => {
    await expect(page.getByRole('heading', { name: 'Momentum', level: 1 })).toBeVisible();
  });

  test('shows the pitch line, word for word', async ({ page }) => {
    // toContainText normalises whitespace and works if the line spans elements.
    await expect(page.locator('body')).toContainText(PITCH);
  });

  test('shows a grid of squares that fills in over five weeks', async ({ page }) => {
    // GUESS: the decorative grid is one image with a name that mentions the
    // squares or the five weeks. A purely decorative grid (aria-hidden) would
    // fail this, and the web agent should give it a name.
    await expect(page.getByRole('img', { name: /square|five weeks|5 weeks/i }).first()).toBeVisible();
  });

  test('has Continue with Google, present but disabled until Google sign-in ships', async ({
    page,
  }) => {
    const button = googleButton(page);
    await expect(button).toBeVisible();
    await expect(button).toBeDisabled();
  });

  test('says one button does both, under the button', async ({ page }) => {
    await expect(page.getByText(BOTH_LINE)).toBeVisible();
    // "The line under the button": it sits below the button on the page.
    const button = await googleButton(page).boundingBox();
    const line = await page.getByText(BOTH_LINE).boundingBox();
    expect(button && line && line.y >= button.y + button.height - 1).toBeTruthy();
  });

  test('links to the Terms and the Privacy Policy', async ({ page }) => {
    const terms = page.getByRole('link', { name: /terms/i });
    const privacy = page.getByRole('link', { name: /privacy/i });
    await expect(terms).toBeVisible();
    await expect(privacy).toBeVisible();
    await expect(terms).toHaveAttribute('href', /.+/);
    await expect(privacy).toHaveAttribute('href', /.+/);
  });

  test('has no other sign-in method in V0', async ({ page }) => {
    await expect(page.getByLabel(/password/i)).toHaveCount(0);
    await expect(page.getByLabel(/e-?mail/i)).toHaveCount(0);
    await expect(page.getByRole('button', { name: /apple|facebook|github|microsoft|email/i })).toHaveCount(0);
    await expect(page.getByRole('link', { name: /apple|facebook|github|microsoft/i })).toHaveCount(0);
  });

  test('offers the Dev sign-in form in the dev cluster', async ({ page }) => {
    const form = devForm(page);
    await expect(form.user).toBeVisible();
    await expect(form.submit).toBeVisible();
    await expect(form.submit).toBeEnabled();
  });

  test('fits the screen width with no sideways scroll', async ({ page }) => {
    const overflow = await page.evaluate(
      () => document.documentElement.scrollWidth - document.documentElement.clientWidth,
    );
    expect(overflow).toBeLessThanOrEqual(0);
  });
});
