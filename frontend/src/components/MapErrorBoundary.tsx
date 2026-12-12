import { Component, type ReactNode } from "react";

/**
 * Keeps a rendering failure in the WebGL map from taking down the whole
 * console: operators still need the fleet list and contact plan.
 */
export class MapErrorBoundary extends Component<{ children: ReactNode }, { error?: Error }> {
  state: { error?: Error } = {};

  static getDerivedStateFromError(error: Error) {
    return { error };
  }

  componentDidCatch(error: Error) {
    console.error("map rendering failed", error);
  }

  render() {
    if (this.state.error) {
      return (
        <div className="map map-error" role="alert">
          <p>The map could not be drawn ({this.state.error.message}).</p>
          <button type="button" className="btn" onClick={() => this.setState({ error: undefined })}>
            Reload map
          </button>
        </div>
      );
    }
    return this.props.children;
  }
}
