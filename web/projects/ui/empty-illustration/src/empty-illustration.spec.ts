import { Component, signal, ChangeDetectionStrategy } from '@angular/core';
import { TestBed } from '@angular/core/testing';

import { EmptyIllustration, type EmptyIllustrationKind } from './empty-illustration';

@Component({
  imports: [EmptyIllustration],
  changeDetection: ChangeDetectionStrategy.Eager,
  template: `<app-empty-illustration [kind]="kind()" data-testid="illustration" />`,
})
class Host {
  readonly kind = signal<EmptyIllustrationKind>('projects');
}

const kinds: EmptyIllustrationKind[] = ['projects', 'issues', 'search', 'notes', 'generic'];

function render(kind: EmptyIllustrationKind): HTMLElement {
  TestBed.configureTestingModule({ imports: [Host] });
  const fixture = TestBed.createComponent(Host);
  fixture.componentInstance.kind.set(kind);
  fixture.detectChanges();
  return fixture.nativeElement as HTMLElement;
}

describe('EmptyIllustration', () => {
  afterEach(() => TestBed.resetTestingModule());

  it.each(kinds)('renders the %s drawing as a decorative svg', (kind) => {
    const svg = render(kind).querySelector('svg');
    expect(svg).not.toBeNull();
    expect(svg?.getAttribute('aria-hidden')).toBe('true');
    expect(svg?.getAttribute('data-kind')).toBe(kind);
    expect(svg?.querySelectorAll('path, rect, circle').length).toBeGreaterThan(0);
  });

  it.each(kinds)('uses no hex or rgb literals in the %s drawing', (kind) => {
    const el = render(kind);
    expect(el.innerHTML).not.toMatch(/#[0-9a-fA-F]{3,6}\b|rgba?\(/);
  });

  it('puts the test id on the svg element', () => {
    expect(render('search').querySelector('svg')?.getAttribute('data-testid')).toBe('illustration');
  });
});

describe('EmptyIllustration with a state photograph', () => {
  afterEach(() => TestBed.resetTestingModule());

  function renderImage(image: string): HTMLElement {
    TestBed.configureTestingModule({ imports: [EmptyIllustration] });
    const fixture = TestBed.createComponent(EmptyIllustration);
    fixture.componentRef.setInput('image', image);
    fixture.detectChanges();
    return fixture.nativeElement as HTMLElement;
  }

  it('draws the photograph instead of the line drawing, decorative and with fixed dimensions', () => {
    const el = renderImage('empty-projects');
    const img = el.querySelector('img');
    expect(el.querySelector('svg')).toBeNull();
    expect(img?.getAttribute('src')).toBe('/images/states/empty-projects.webp');
    expect(img?.getAttribute('alt')).toBe('');
    expect(img?.getAttribute('width')).toBe('960');
    expect(img?.getAttribute('height')).toBe('640');
    expect(img?.getAttribute('loading')).toBe('lazy');
    expect(img?.getAttribute('decoding')).toBe('async');
  });

  it('keeps the line drawing when no image is given', () => {
    TestBed.configureTestingModule({ imports: [EmptyIllustration] });
    const fixture = TestBed.createComponent(EmptyIllustration);
    fixture.detectChanges();
    expect(fixture.nativeElement.querySelector('svg')).not.toBeNull();
    expect(fixture.nativeElement.querySelector('img')).toBeNull();
  });
});
